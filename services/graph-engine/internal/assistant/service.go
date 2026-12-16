// Package assistant answers questions about a user's graph through the intelligence
// service. It owns the daily question budget and the answer cache, because
// graph-engine is the only service with a Redis connection: the Python service stays
// stateless, which is what lets it fit a 512 MB free instance.
package assistant

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/uigs/pkg/models"
)

// ErrDisabled means no intelligence service is configured.
var ErrDisabled = errors.New("assistant is not configured")

// ErrQuota means the user has asked as many questions as their daily budget allows.
var ErrQuota = errors.New("daily question limit reached")

// ErrDemoResting means the shared demo account has answered as many questions as it
// can today. That counter is shared by every visitor, so it is not this visitor's
// budget: saying so is the difference between "you used your questions" and "the
// demo is resting".
var ErrDemoResting = errors.New("the demo has answered as many questions as it can today")

// ErrQuestionTooLong means the question is longer than a prompt should carry.
var ErrQuestionTooLong = errors.New("question is too long")

// maxQuestionLen matches the GraphQL layer: a question is a sentence or two, and the
// limit keeps one request from filling a free-tier model quota with prompt.
const maxQuestionLen = 500

// Store supplies the graph slice a question needs.
type Store interface {
	AssistantContext(ctx context.Context, userID string) (models.AskContext, error)
}

// Client asks the model; intelclient.Client implements it.
type Client interface {
	Ask(ctx context.Context, req models.AskRequest) (models.AskResponse, error)
}

// Identity reports the model and prompt the answers come from (optional). Including
// them in the cache key is what stops an answer produced by an old model or an old
// prompt from being served after either changed.
type Identity interface {
	AssistantIdentity(ctx context.Context) (model, promptVersion string)
}

// Budget charges one question against the caller's daily allowance (optional).
type Budget interface {
	Take(ctx context.Context, userID string, limit int) (ok bool, err error)
}

// Cache keeps answers by question and graph fingerprint (optional).
type Cache interface {
	Load(ctx context.Context, userID, fingerprint string) (models.AskResponse, bool)
	Save(ctx context.Context, userID, fingerprint string, answer models.AskResponse)
}

// Config tunes the assistant.
type Config struct {
	// DailyQuota is how many questions one user may ask per day.
	DailyQuota int
	// DemoUserID is the shared demo account. Its questions come from one counter that
	// every visitor adds to, so it gets its own allowance and its own message.
	DemoUserID string
	// DemoDailyQuota is that allowance: wide enough that a busy evening does not close
	// the demo, small enough to stay inside a free model tier's daily requests.
	DemoDailyQuota int
}

// Service answers questions for the API.
type Service struct {
	store    Store
	client   Client   // nil when no intelligence service is configured
	budget   Budget   // nil disables the quota
	cache    Cache    // nil disables caching
	identity Identity // nil leaves the model out of the cache key
	cfg      Config
	logger   *slog.Logger
}

// New wires the service. client, budget and cache may be nil.
func New(store Store, client Client, budget Budget, cache Cache, cfg Config, logger *slog.Logger) *Service {
	if cfg.DailyQuota <= 0 {
		cfg.DailyQuota = 20
	}
	if cfg.DemoDailyQuota <= 0 {
		cfg.DemoDailyQuota = 60
	}
	return &Service{store: store, client: client, budget: budget, cache: cache, cfg: cfg, logger: logger}
}

// WithIdentity attaches the model and prompt the answers come from. Safe with nil.
func (s *Service) WithIdentity(id Identity) *Service {
	s.identity = id
	return s
}

// Enabled reports whether questions can be answered at all.
func (s *Service) Enabled() bool { return s.client != nil }

// Ask answers one question about the caller's graph. Any change the model proposes
// comes back as a proposal: nothing here writes to the graph.
func (s *Service) Ask(ctx context.Context, userID, question string, revealPrivate bool) (models.AskResponse, error) {
	if s.client == nil {
		return models.AskResponse{}, ErrDisabled
	}
	if len(question) > maxQuestionLen {
		return models.AskResponse{}, ErrQuestionTooLong
	}
	graphContext, err := s.store.AssistantContext(ctx, userID)
	if err != nil {
		return models.AskResponse{}, err
	}
	model, promptVersion := "", ""
	if s.identity != nil {
		model, promptVersion = s.identity.AssistantIdentity(ctx)
	}
	fingerprint, err := fingerprint(question, graphContext, model, promptVersion, revealPrivate)
	if err != nil {
		return models.AskResponse{}, err
	}
	if s.cache != nil {
		if cached, ok := s.cache.Load(ctx, userID, fingerprint); ok {
			return cached, nil
		}
	}
	answer, err := s.client.Ask(ctx, models.AskRequest{Question: question, Context: graphContext, RevealPrivate: revealPrivate})
	if err != nil {
		return models.AskResponse{}, err
	}
	// The question is charged after the model answered, so a provider timeout or a
	// rate limit does not cost the user one of their questions. A user who is already
	// over quota still pays for this one model call; that is the cheaper mistake.
	if s.budget != nil {
		limit, exhausted := s.cfg.DailyQuota, ErrQuota
		if s.cfg.DemoUserID != "" && userID == s.cfg.DemoUserID {
			limit, exhausted = s.cfg.DemoDailyQuota, ErrDemoResting
		}
		ok, err := s.budget.Take(ctx, userID, limit)
		if err != nil {
			// Redis trouble must not block the assistant; it only costs the guarantee.
			s.log().Warn("assistant quota unavailable", "user_id", userID, "error", err)
		} else if !ok {
			return models.AskResponse{}, exhausted
		}
	}
	// A proposal is only actionable if it names a claim the model was shown: the
	// model cannot know a claim id it never saw, so one that comes back is made up.
	answer.Proposals = knownClaims(answer.Proposals, graphContext.Conflicts)
	if s.cache != nil {
		s.cache.Save(ctx, userID, fingerprint, answer)
	}
	s.log().Info("assistant answered", "user_id", userID, "provider", answer.Provider,
		"proposals", len(answer.Proposals), "conflicts", len(graphContext.Conflicts))
	return answer, nil
}

// knownClaims drops proposals that do not name a claim from the context.
func knownClaims(proposals []models.LinkProposal, conflicts []models.AskConflict) []models.LinkProposal {
	if len(proposals) == 0 {
		return proposals
	}
	known := make(map[string]bool, 2*len(conflicts))
	for _, c := range conflicts {
		known[c.ClaimAID], known[c.ClaimBID] = true, true
	}
	kept := proposals[:0]
	for _, p := range proposals {
		if known[p.PreferredClaimID] {
			kept = append(kept, p)
		}
	}
	return kept
}

// fingerprint identifies a question against the graph it was asked about, so an
// answer is never served for a graph that has changed since.
func fingerprint(question string, graphContext models.AskContext, model, promptVersion string, revealPrivate bool) (string, error) {
	raw, err := json.Marshal(struct {
		Question      string            `json:"question"`
		Context       models.AskContext `json:"context"`
		Model         string            `json:"model"`
		PromptVersion string            `json:"prompt_version"`
		RevealPrivate bool              `json:"reveal_private"`
	}{Question: question, Context: graphContext, Model: model, PromptVersion: promptVersion, RevealPrivate: revealPrivate})
	if err != nil {
		return "", fmt.Errorf("fingerprinting question: %w", err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16]), nil
}

func (s *Service) log() *slog.Logger {
	if s.logger != nil {
		return s.logger
	}
	return slog.Default()
}
