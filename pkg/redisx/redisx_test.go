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

func TestRateLimiter_SlidingWindow(t *testing.T) {
	rdb, _ := newClient(t)
	l := NewRateLimiter(rdb)
	ctx := context.Background()
	// Starts 10 s before a minute boundary, where a fixed window would reset the count.
	clock := time.Date(2026, 1, 1, 10, 0, 50, 0, time.UTC)
	l.now = func() time.Time { return clock }

	hit := func(want bool, when string) {
		t.Helper()
		ok, err := l.Allow(ctx, "k", 3, time.Minute)
		if err != nil || ok != want {
			t.Fatalf("%s: allowed=%v err=%v, want %v", when, ok, err, want)
		}
	}
	for range 3 {
		hit(true, "first three at :50")
	}
	clock = clock.Add(20 * time.Second) // 10:01:10, past the boundary
	hit(false, "20 s later, across the minute boundary")
	clock = clock.Add(41 * time.Second) // 61 s after the first three
	hit(true, "once the first hits are a full window old")
}

func TestRateLimiter_RefusedHitsAreNotStored(t *testing.T) {
	rdb, mr := newClient(t)
	l := NewRateLimiter(rdb)
	ctx := context.Background()
	for range 50 {
		if _, err := l.Allow(ctx, "flood", 3, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	// A flood must not grow Redis memory: only allowed hits are kept.
	members, err := mr.ZMembers("rl:flood")
	if err != nil || len(members) != 3 {
		t.Fatalf("stored %d hits (err %v), want 3", len(members), err)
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
