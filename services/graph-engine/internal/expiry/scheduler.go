// Package expiry marks credentials expired once their expiration date passes.
package expiry

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/uigs/graph-engine/internal/graph"
)

// queueKey is a sorted set: member "userID|credentialID", score = expiry unix time.
const queueKey = "expiry:credentials"

// popDue removes and returns due members in one step, so two replicas never
// expire the same credential twice.
var popDue = redis.NewScript(`
local due = redis.call('ZRANGEBYSCORE', KEYS[1], '-inf', ARGV[1], 'LIMIT', 0, tonumber(ARGV[2]))
if #due > 0 then redis.call('ZREM', KEYS[1], unpack(due)) end
return due`)

// Store is the slice of the graph store the scheduler needs.
type Store interface {
	ExpireCredential(ctx context.Context, credentialID string) (bool, error)
	ExpiringCredentials(ctx context.Context) ([]graph.ExpiringCredential, error)
}

// Scheduler queues credentials by expiry time and expires them on a ticker.
type Scheduler struct {
	rdb       *redis.Client
	store     Store
	onExpired func(ctx context.Context, userID string)
	interval  time.Duration
	batch     int
	logger    *slog.Logger
	now       func() time.Time
}

// New returns a scheduler; onExpired runs for each expired credential's user.
func New(rdb *redis.Client, store Store, onExpired func(context.Context, string), logger *slog.Logger) *Scheduler {
	return &Scheduler{
		rdb: rdb, store: store, onExpired: onExpired,
		interval: time.Minute, batch: 100, logger: logger, now: time.Now,
	}
}

// Schedule queues one credential. Re-scheduling the same credential just moves it.
func (s *Scheduler) Schedule(ctx context.Context, userID, credentialID, expirationDate string) error {
	at, err := ParseExpiration(expirationDate)
	if err != nil {
		return err
	}
	return s.rdb.ZAdd(ctx, queueKey, redis.Z{Score: float64(at.Unix()), Member: userID + "|" + credentialID}).Err()
}

// Reconcile re-queues every active expiring credential in Neo4j, which repairs
// the queue after Redis lost data (free tiers have no persistence guarantee).
func (s *Scheduler) Reconcile(ctx context.Context) (int, error) {
	creds, err := s.store.ExpiringCredentials(ctx)
	if err != nil {
		return 0, err
	}
	queued := 0
	for _, c := range creds {
		if err := s.Schedule(ctx, c.UserID, c.CredentialID, c.ExpirationDate); err != nil {
			s.logger.Warn("skipping credential with unusable expiration date",
				"credential_id", c.CredentialID, "expiration_date", c.ExpirationDate, "error", err)
			continue
		}
		queued++
	}
	return queued, nil
}

// Run reconciles once, then expires due credentials every interval until ctx ends.
func (s *Scheduler) Run(ctx context.Context) {
	if n, err := s.Reconcile(ctx); err != nil {
		s.logger.Warn("expiry reconcile failed", "error", err)
	} else {
		s.logger.Info("expiry queue reconciled", "credentials", n)
	}
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		if _, err := s.Tick(ctx); err != nil {
			s.logger.Warn("expiry tick failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Tick expires every credential that is due now and returns how many it expired.
func (s *Scheduler) Tick(ctx context.Context) (int, error) {
	now := s.now()
	due, err := popDue.Run(ctx, s.rdb, []string{queueKey}, now.Unix(), s.batch).StringSlice()
	if err != nil {
		return 0, fmt.Errorf("popping due credentials: %w", err)
	}
	expired := 0
	for _, member := range due {
		userID, credentialID, ok := strings.Cut(member, "|")
		if !ok {
			s.logger.Warn("dropping malformed expiry entry", "member", member)
			continue
		}
		found, err := s.store.ExpireCredential(ctx, credentialID)
		if err != nil {
			s.requeue(ctx, member, now.Add(s.interval))
			s.logger.Warn("expiring credential failed; will retry", "credential_id", credentialID, "error", err)
			continue
		}
		if !found {
			continue // the graph was rebuilt and this node is gone
		}
		expired++
		if s.onExpired != nil {
			s.onExpired(ctx, userID)
		}
	}
	return expired, nil
}

func (s *Scheduler) requeue(ctx context.Context, member string, at time.Time) {
	if err := s.rdb.ZAdd(ctx, queueKey, redis.Z{Score: float64(at.Unix()), Member: member}).Err(); err != nil {
		// Reconcile on the next restart will pick it up again.
		s.logger.Error("requeueing expiry failed", "member", member, "error", err)
	}
}

// ParseExpiration accepts the date formats credentials use in practice. A bare
// date means the credential is valid through that whole day (UTC).
func ParseExpiration(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		return t.AddDate(0, 0, 1), nil
	}
	return time.Time{}, fmt.Errorf("unrecognised expiration date %q", s)
}
