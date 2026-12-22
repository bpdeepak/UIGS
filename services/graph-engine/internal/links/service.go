// Package links turns a user's credentials into link suggestions, records the user's
// answers, and keeps the graph's LIKELY_SAME edges in step with the scorer.
package links

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/uigs/graph-engine/internal/decisions"
	"github.com/uigs/graph-engine/internal/graph"
	"github.com/uigs/graph-engine/internal/intelclient"
	"github.com/uigs/pkg/models"
)

// Store is the slice of the graph store link suggestions need.
type Store interface {
	LinkableCredentials(ctx context.Context, userID string) ([]graph.LinkableCredential, error)
	DecidedLinks(ctx context.Context, userID string) (map[string]bool, error)
	CheckLink(ctx context.Context, userID, sourceID, targetID string) (graph.LinkRef, error)
	SaveLinkSuggestions(ctx context.Context, userID string, suggestions []graph.LinkSuggestion) error
	ApplyLinkDecision(ctx context.Context, userID string, d models.LinkDecision) (bool, error)
}

// Scorer scores candidate pairs; intelclient.Client implements it.
type Scorer interface {
	Score(ctx context.Context, pairs []models.LinkPair, threshold float64) (intelclient.ScoreResult, error)
}

// LabelRecorder stores the user's answers in the audit log, so they survive a graph
// rebuild and can be used to retrain the scorer. decisions.Client implements it.
type LabelRecorder interface {
	RecordLink(ctx context.Context, userID string, d models.LinkDecision) error
}

// Cache keeps the last answer per user (optional).
type Cache interface {
	Load(ctx context.Context, userID string) (suggestions []graph.LinkSuggestion, at time.Time, ok bool)
	Save(ctx context.Context, userID string, suggestions []graph.LinkSuggestion, at time.Time)
	Invalidate(ctx context.Context, userID string)
}

// Invalidator drops cached views of a user's graph. Reading a graph is cached, and this
// service writes it on two paths of its own - the LIKELY_SAME edges and a decision - so
// it has to say when the cached copy is stale.
type Invalidator interface {
	Invalidate(ctx context.Context, userID string)
}

// maxStoredSuggestions caps the list that is cached and written to the graph. The
// dashboard shows a handful; keeping a bounded list keeps the Redis value and the
// Neo4j write small whatever the graph looks like.
const maxStoredSuggestions = 50

// Config tunes how suggestions are produced.
type Config struct {
	// Threshold is the score a pair needs to be suggested (the scorer's default is 0.6).
	Threshold float64
	// MaxPairs caps how many pairs go to the scorer in one request.
	MaxPairs int
	// FreshFor is how long a cached answer is served without asking the scorer again.
	FreshFor time.Duration
}

// Service answers link questions for the API.
type Service struct {
	store  Store
	scorer Scorer // nil when no intelligence service is configured
	labels LabelRecorder
	cache  Cache // nil disables caching
	cfg    Config
	logger *slog.Logger
	now    func() time.Time
	// invalidate is optional: without it the graph is still written, and the cached
	// copy of it goes stale until its own expiry.
	invalidate Invalidator
}

// New wires the service. scorer, labels and cache may be nil.
func New(store Store, scorer Scorer, labels LabelRecorder, cache Cache, cfg Config, logger *slog.Logger) *Service {
	if cfg.Threshold <= 0 {
		cfg.Threshold = 0.6
	}
	if cfg.MaxPairs <= 0 {
		cfg.MaxPairs = 200
	}
	if cfg.FreshFor <= 0 {
		cfg.FreshFor = 10 * time.Minute
	}
	return &Service{store: store, scorer: scorer, labels: labels, cache: cache, cfg: cfg, logger: logger, now: time.Now}
}

// WithInvalidator drops the user's cached graph whenever new LIKELY_SAME edges are
// written, so the panel and the graph view agree as soon as the scorer has spoken.
func (s *Service) WithInvalidator(inv Invalidator) *Service {
	s.invalidate = inv
	return s
}

// Enabled reports whether suggestions can be produced at all.
func (s *Service) Enabled() bool { return s.scorer != nil }

// Suggest returns the caller's suggested links, best first. An empty list means the
// graph has nothing worth suggesting, not that something failed.
func (s *Service) Suggest(ctx context.Context, userID string, limit int) ([]graph.LinkSuggestion, error) {
	if s.scorer == nil {
		return nil, nil
	}
	if cached, at, ok := s.load(ctx, userID); ok && s.now().Sub(at) < s.cfg.FreshFor {
		return trim(cached, limit), nil
	}

	creds, err := s.store.LinkableCredentials(ctx, userID)
	if err != nil {
		return nil, err
	}
	decided, err := s.store.DecidedLinks(ctx, userID)
	if err != nil {
		return nil, err
	}
	candidates := graph.Candidates(creds, decided, s.cfg.MaxPairs)
	if len(candidates) == 0 {
		return nil, nil
	}

	result, err := s.scorer.Score(ctx, graph.Pairs(candidates), s.cfg.Threshold)
	if errors.Is(err, intelclient.ErrRejected) {
		// A rejected request means the two services disagree about the contract or the
		// secret, which will not fix itself. Say so: the alternative is a panel that
		// looks like "nothing to suggest" for ever.
		s.log().Error("link scoring rejected by the intelligence service", "user_id", userID, "error", err)
		return nil, fmt.Errorf("scoring links: %w", err)
	}
	if err != nil {
		// The scorer sleeps on the free plan. Show the last answer instead of an
		// error, and try again on the next request.
		s.log().Warn("link scoring failed, serving the previous suggestions", "user_id", userID, "error", err)
		if stale, _, ok := s.load(ctx, userID); ok {
			return trim(stale, limit), nil
		}
		return nil, nil
	}

	suggestions := graph.Suggestions(result.Scores, candidates, maxStoredSuggestions)
	s.save(ctx, userID, suggestions)
	// The graph shows the same suggestions the panel does; failing to write them is
	// not worth failing the query over.
	if err := s.store.SaveLinkSuggestions(ctx, userID, suggestions); err != nil {
		s.log().Warn("could not write link suggestions to the graph", "user_id", userID, "error", err)
	} else if s.invalidate != nil {
		s.invalidate.Invalidate(ctx, userID)
	}
	s.log().Info("link suggestions scored", "user_id", userID, "pairs", len(candidates),
		"model", result.Model, "suggested", len(suggestions))
	return trim(suggestions, limit), nil
}

// Confirm records that the two credentials describe the same person.
func (s *Service) Confirm(ctx context.Context, userID, sourceID, targetID string) (bool, error) {
	return s.decide(ctx, userID, sourceID, targetID, true)
}

// Reject records that they do not, so the pair is not suggested again.
func (s *Service) Reject(ctx context.Context, userID, sourceID, targetID string) (bool, error) {
	return s.decide(ctx, userID, sourceID, targetID, false)
}

// decide records the answer in the audit log first, then applies it to the graph.
// The recorded decision is what stands: if applying it fails, its queued event
// applies it, exactly as conflict resolutions work.
func (s *Service) decide(ctx context.Context, userID, sourceID, targetID string, confirmed bool) (bool, error) {
	ref, err := s.store.CheckLink(ctx, userID, sourceID, targetID)
	if err != nil {
		return false, err
	}
	d := models.LinkDecision{SourceID: ref.SourceID, TargetID: ref.TargetID, Confirmed: confirmed}
	if s.labels != nil {
		switch err := s.labels.RecordLink(ctx, userID, d); {
		case errors.Is(err, decisions.ErrAlreadyDecided):
			return false, graph.ErrLinkAlreadyDecided
		case err != nil:
			s.log().Error("recording link decision failed", "user_id", userID, "error", err)
			return false, fmt.Errorf("recording link decision: %w", err)
		}
	}
	if _, err := s.store.ApplyLinkDecision(ctx, userID, d); err != nil {
		s.log().Warn("applying link decision failed; its queued event will apply it", "user_id", userID, "error", err)
	}
	// Both caches hold an answer this decision has just changed: the suggestions list,
	// where the pair is now answered, and the graph, whose edges moved. They are dropped
	// here, beside the write, so a caller that is not the resolver cannot drop one and
	// forget the other.
	if s.cache != nil {
		s.cache.Invalidate(ctx, userID)
	}
	if s.invalidate != nil {
		s.invalidate.Invalidate(ctx, userID)
	}
	return true, nil
}

// Invalidate drops the cached suggestions for a user, after their graph changed.
func (s *Service) Invalidate(ctx context.Context, userID string) {
	if s.cache != nil {
		s.cache.Invalidate(ctx, userID)
	}
}

func (s *Service) load(ctx context.Context, userID string) ([]graph.LinkSuggestion, time.Time, bool) {
	if s.cache == nil {
		return nil, time.Time{}, false
	}
	return s.cache.Load(ctx, userID)
}

func (s *Service) save(ctx context.Context, userID string, suggestions []graph.LinkSuggestion) {
	if s.cache != nil {
		s.cache.Save(ctx, userID, suggestions, s.now())
	}
}

func (s *Service) log() *slog.Logger {
	if s.logger != nil {
		return s.logger
	}
	return slog.Default()
}

func trim(suggestions []graph.LinkSuggestion, limit int) []graph.LinkSuggestion {
	if limit > 0 && len(suggestions) > limit {
		return suggestions[:limit]
	}
	return suggestions
}
