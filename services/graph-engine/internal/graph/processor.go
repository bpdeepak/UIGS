package graph

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/uigs/pkg/models"
)

// Applier writes events to the graph; *Store implements it.
type Applier interface {
	Apply(ctx context.Context, d Decomposition) (ApplyResult, error)
	// ApplyDecision resolves a conflict; changed is false if it was already resolved or is gone.
	ApplyDecision(ctx context.Context, userID string, d models.Decision) (changed bool, err error)
	// ApplyLinkDecision records a link confirmation or rejection in the graph.
	ApplyLinkDecision(ctx context.Context, userID string, d models.LinkDecision) (changed bool, err error)
	// ReplaceUserGraph swaps the user's credentials for ds in one transaction.
	ReplaceUserGraph(ctx context.Context, userID string, ds []Decomposition) ([]ApplyResult, error)
}

// Hooks are optional callbacks run after an event is applied. Both are
// best-effort: the graph write is already committed when they run.
type Hooks struct {
	// GraphChanged runs when the user's graph changed (cache invalidation).
	GraphChanged func(ctx context.Context, userID string)
	// CredentialStored runs for every applied credential, redeliveries included,
	// so a lost expiry entry is re-added when the event is replayed.
	CredentialStored func(ctx context.Context, userID, credentialID, expirationDate string)
	// GraphReset runs after a whole graph was replaced. The nightly demo reset is
	// the reason: a fresh graph should not arrive with yesterday's spent budget.
	GraphReset func(ctx context.Context, userID string)
}

// Processor turns one queue message into graph writes.
type Processor struct {
	store  Applier
	hooks  Hooks
	logger *slog.Logger
}

// NewProcessor wires a processor to its store.
func NewProcessor(store Applier, hooks Hooks, logger *slog.Logger) *Processor {
	return &Processor{store: store, hooks: hooks, logger: logger}
}

// Handle decomposes the event and applies it; it implements consumer.Handler.
func (p *Processor) Handle(ctx context.Context, msg models.QueueMessage) error {
	switch msg.SourceType {
	case models.SourceTypeDecision:
		return p.handleDecision(ctx, msg)
	case models.SourceTypeReset:
		return p.handleReset(ctx, msg)
	case models.SourceTypeLink:
		return p.handleLink(ctx, msg)
	}
	d, err := Decompose(msg)
	if err != nil {
		return err
	}
	res, err := p.store.Apply(ctx, d)
	if err != nil {
		return err
	}
	if !res.Duplicate && p.hooks.GraphChanged != nil {
		p.hooks.GraphChanged(ctx, d.UserID)
	}
	if res.CredentialID != "" && d.Credential.ExpirationDate != "" && p.hooks.CredentialStored != nil {
		p.hooks.CredentialStored(ctx, d.UserID, res.CredentialID, d.Credential.ExpirationDate)
	}
	p.logger.Info("event applied",
		"event_id", msg.EventID, "user_id", msg.UserID, "source_type", msg.SourceType,
		"duplicate", res.Duplicate, "claims", res.Claims, "conflicts", res.Conflicts)
	return nil
}

func (p *Processor) handleDecision(ctx context.Context, msg models.QueueMessage) error {
	d, err := decodeDecision(msg)
	if err != nil {
		return err
	}
	changed, err := p.store.ApplyDecision(ctx, msg.UserID, d)
	if err != nil {
		return err
	}
	if changed && p.hooks.GraphChanged != nil {
		p.hooks.GraphChanged(ctx, msg.UserID)
	}
	p.logger.Info("decision applied", "event_id", msg.EventID, "user_id", msg.UserID,
		"conflict_id", d.ConflictID, "changed", changed)
	return nil
}

func (p *Processor) handleLink(ctx context.Context, msg models.QueueMessage) error {
	d, err := decodeLink(msg)
	if err != nil {
		return err
	}
	changed, err := p.store.ApplyLinkDecision(ctx, msg.UserID, d)
	if err != nil {
		return err
	}
	if changed && p.hooks.GraphChanged != nil {
		p.hooks.GraphChanged(ctx, msg.UserID)
	}
	p.logger.Info("link decision applied", "event_id", msg.EventID, "user_id", msg.UserID,
		"source_id", d.SourceID, "target_id", d.TargetID, "confirmed", d.Confirmed)
	return nil
}

func (p *Processor) handleReset(ctx context.Context, msg models.QueueMessage) error {
	ds, reset, err := decodeReset(msg)
	if err != nil {
		return err
	}
	results, err := p.store.ReplaceUserGraph(ctx, msg.UserID, ds)
	if err != nil {
		return err
	}
	if p.hooks.GraphChanged != nil {
		p.hooks.GraphChanged(ctx, msg.UserID)
	}
	if p.hooks.GraphReset != nil {
		p.hooks.GraphReset(ctx, msg.UserID)
	}
	for i, res := range results {
		if exp := ds[i].Credential.ExpirationDate; exp != "" && p.hooks.CredentialStored != nil {
			p.hooks.CredentialStored(ctx, msg.UserID, res.CredentialID, exp)
		}
	}
	applied, err := p.replayLinks(ctx, msg.UserID, reset.Links)
	if err != nil {
		return err
	}
	p.logger.Info("graph reset", "event_id", msg.EventID, "user_id", msg.UserID, "credentials", len(ds),
		"links_replayed", applied, "links_carried", len(reset.Links))
	return nil
}

// replayLinks puts the user's recorded answers back on a rebuilt graph. The audit log
// owns them, so a pair the user already answered stays answered: a suggestion the
// user cannot answer again would be a trap. A decision whose credentials are no
// longer in the graph is skipped, not an error.
func (p *Processor) replayLinks(ctx context.Context, userID string, links []models.LinkDecision) (int, error) {
	applied := 0
	for _, d := range links {
		changed, err := p.store.ApplyLinkDecision(ctx, userID, d)
		if err != nil {
			return applied, fmt.Errorf("replaying link decision: %w", err)
		}
		if changed {
			applied++
		}
	}
	return applied, nil
}

// decodeReset turns each carried credential into the decomposition its own VC event would have had.
func decodeReset(msg models.QueueMessage) ([]Decomposition, models.Reset, error) {
	var r models.Reset
	raw, err := json.Marshal(msg.Payload)
	if err == nil {
		err = json.Unmarshal(raw, &r)
	}
	if err != nil {
		return nil, r, fmt.Errorf("%w: reset payload: %v", ErrInvalidEvent, err)
	}
	if msg.UserID == "" {
		return nil, r, fmt.Errorf("%w: reset needs a user", ErrInvalidEvent)
	}
	ds := make([]Decomposition, 0, len(r.Credentials))
	for i, c := range r.Credentials {
		if c.EventID == "" {
			return nil, r, fmt.Errorf("%w: reset credential %d has no event id", ErrInvalidEvent, i)
		}
		d, err := Decompose(models.QueueMessage{
			EventID: c.EventID, UserID: msg.UserID, SourceType: models.SourceTypeVC, Payload: c.Payload, Timestamp: msg.Timestamp,
		})
		if err != nil {
			return nil, r, fmt.Errorf("reset credential %d: %w", i, err)
		}
		ds = append(ds, d)
	}
	for i, l := range r.Links {
		if l.SourceID == "" || l.TargetID == "" || l.SourceID == l.TargetID {
			return nil, r, fmt.Errorf("%w: reset link %d needs two different credentials", ErrInvalidEvent, i)
		}
	}
	return ds, r, nil
}

func decodeLink(msg models.QueueMessage) (models.LinkDecision, error) {
	var d models.LinkDecision
	raw, err := json.Marshal(msg.Payload)
	if err == nil {
		err = json.Unmarshal(raw, &d)
	}
	if err != nil {
		return d, fmt.Errorf("%w: link decision payload: %v", ErrInvalidEvent, err)
	}
	if msg.UserID == "" || d.SourceID == "" || d.TargetID == "" || d.SourceID == d.TargetID {
		return d, fmt.Errorf("%w: link decision needs a user and two different credentials", ErrInvalidEvent)
	}
	return d, nil
}

func decodeDecision(msg models.QueueMessage) (models.Decision, error) {
	var d models.Decision
	raw, err := json.Marshal(msg.Payload)
	if err == nil {
		err = json.Unmarshal(raw, &d)
	}
	if err != nil {
		return d, fmt.Errorf("%w: decision payload: %v", ErrInvalidEvent, err)
	}
	if msg.UserID == "" || d.ConflictID == "" || d.ClaimAID == "" || d.ClaimBID == "" ||
		(d.PreferredClaimID != d.ClaimAID && d.PreferredClaimID != d.ClaimBID) {
		return d, fmt.Errorf("%w: decision needs a user, a conflict, both claims and one of them preferred", ErrInvalidEvent)
	}
	return d, nil
}
