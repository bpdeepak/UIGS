package redisx

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func newClient(t *testing.T) (*redis.Client, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	return redis.NewClient(&redis.Options{Addr: mr.Addr()}), mr
}

func TestRateLimiter(t *testing.T) {
	rdb, mr := newClient(t)
	l := NewRateLimiter(rdb)
	ctx := context.Background()

	for i := 1; i <= 3; i++ {
		ok, err := l.Allow(ctx, "user-1", 3, time.Minute)
		if err != nil || !ok {
			t.Fatalf("hit %d: allowed=%v err=%v, want allowed", i, ok, err)
		}
	}
	if ok, _ := l.Allow(ctx, "user-1", 3, time.Minute); ok {
		t.Error("4th hit allowed, want blocked")
	}
	if ok, _ := l.Allow(ctx, "user-2", 3, time.Minute); !ok {
		t.Error("other key blocked, want independent limits")
	}

	// Buckets must expire so Redis memory doesn't grow forever.
	for _, k := range mr.Keys() {
		if mr.TTL(k) <= 0 {
			t.Errorf("key %s has no TTL", k)
		}
	}
}

func TestIdempotency(t *testing.T) {
	rdb, _ := newClient(t)
	idem := NewIdempotency(rdb, time.Hour)
	ctx := context.Background()

	if v, err := idem.Begin(ctx, "k1"); err != nil || v != "" {
		t.Fatalf("first Begin = %q, %v; want claimed", v, err)
	}
	if _, err := idem.Begin(ctx, "k1"); !errors.Is(err, ErrInProgress) {
		t.Fatalf("concurrent Begin err = %v, want ErrInProgress", err)
	}
	if err := idem.Complete(ctx, "k1", "event-123"); err != nil {
		t.Fatal(err)
	}
	if v, err := idem.Begin(ctx, "k1"); err != nil || v != "event-123" {
		t.Fatalf("replayed Begin = %q, %v; want stored result", v, err)
	}

	// A failed request releases its key so the client can retry.
	if _, err := idem.Begin(ctx, "k2"); err != nil {
		t.Fatal(err)
	}
	if err := idem.Abort(ctx, "k2"); err != nil {
		t.Fatal(err)
	}
	if v, err := idem.Begin(ctx, "k2"); err != nil || v != "" {
		t.Fatalf("Begin after Abort = %q, %v; want claimed again", v, err)
	}
}
