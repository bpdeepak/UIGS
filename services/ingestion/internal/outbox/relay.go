// Package outbox moves committed events from the Postgres outbox to RabbitMQ.
package outbox

import (
	"context"
	"log/slog"
	"time"

	"github.com/uigs/ingestion/internal/repository"
)

// Store is the part of the repository the relay needs.
type Store interface {
	PublishPending(ctx context.Context, limit int, publish repository.PublishFunc) (int, error)
}

// Relay publishes outbox rows. It is event-driven rather than polling: polling
// Postgres every second would keep serverless Postgres (Neon) awake all month.
// Delivery is at-least-once; the graph engine ignores duplicate event ids.
type Relay struct {
	store      Store
	publish    repository.PublishFunc
	logger     *slog.Logger
	kick       chan struct{}
	batchSize  int
	maxBackoff time.Duration
}

// NewRelay builds a relay; call Run in its own goroutine and Kick after each insert.
func NewRelay(store Store, publish repository.PublishFunc, logger *slog.Logger) *Relay {
	return &Relay{
		store: store, publish: publish, logger: logger,
		kick: make(chan struct{}, 1), batchSize: 50, maxBackoff: time.Minute,
	}
}

// Kick asks the relay to publish soon. It never blocks; extra kicks coalesce.
func (r *Relay) Kick() {
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

// Run sweeps once at startup (to pick up rows left by a crash), then waits for kicks.
// After a failure it keeps retrying with backoff until the outbox is empty.
func (r *Relay) Run(ctx context.Context) {
	r.Kick()
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.kick:
			r.drain(ctx)
		}
	}
}

func (r *Relay) drain(ctx context.Context) {
	backoff := min(time.Second, r.maxBackoff)
	for ctx.Err() == nil {
		n, err := r.store.PublishPending(ctx, r.batchSize, r.publish)
		if err != nil {
			r.logger.Warn("outbox publish failed, will retry", "error", err, "published", n, "backoff", backoff)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, r.maxBackoff)
			continue
		}
		if n > 0 {
			r.logger.Info("outbox published", "count", n)
		}
		if n < r.batchSize {
			return
		}
		backoff = min(time.Second, r.maxBackoff)
	}
}

// RunOnce publishes until the outbox is empty or a publish fails (used by the replay command).
func (r *Relay) RunOnce(ctx context.Context) (int, error) {
	total := 0
	for {
		n, err := r.store.PublishPending(ctx, r.batchSize, r.publish)
		total += n
		if err != nil || n < r.batchSize {
			return total, err
		}
	}
}
