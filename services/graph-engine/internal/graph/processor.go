package graph

import (
	"context"
	"log/slog"

	"github.com/uigs/pkg/models"
)

// Applier writes a decomposed event; *Store implements it.
type Applier interface {
	Apply(ctx context.Context, d Decomposition) (ApplyResult, error)
}

// Hooks are optional callbacks run after an event is applied. Both are
// best-effort: the graph write is already committed when they run.
type Hooks struct {
	// GraphChanged runs when the user's graph changed (cache invalidation).
	GraphChanged func(ctx context.Context, userID string)
	// CredentialStored runs for every applied credential, redeliveries included,
	// so a lost expiry entry is re-added when the event is replayed.
	CredentialStored func(ctx context.Context, userID, credentialID, expirationDate string)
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
