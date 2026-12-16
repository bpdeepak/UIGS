package assistant

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/uigs/pkg/models"
)

func newRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return mr, rdb
}

func TestRedisBudget_CountsPerDay(t *testing.T) {
	mr, rdb := newRedis(t)
	budget := NewRedisBudget(rdb)
	budget.now = func() time.Time { return time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC) }
	ctx := context.Background()

	for i := 1; i <= 3; i++ {
		ok, err := budget.Take(ctx, "u1", 3)
		if err != nil || !ok {
			t.Fatalf("question %d: ok=%v err=%v", i, ok, err)
		}
	}
	if ok, _ := budget.Take(ctx, "u1", 3); ok {
		t.Error("the fourth question must be refused")
	}
	// Another user has their own budget.
	if ok, _ := budget.Take(ctx, "u2", 3); !ok {
		t.Error("one user's questions must not spend another's")
	}
	// The next day starts again.
	budget.now = func() time.Time { return time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC) }
	if ok, _ := budget.Take(ctx, "u1", 3); !ok {
		t.Error("a new day must reset the budget")
	}
	if ttl := mr.TTL("assist:u1:20261215"); ttl <= 0 {
		t.Errorf("the day's counter must expire, ttl=%v", ttl)
	}
}

func TestRedisBudget_ResetStartsTheDayAgain(t *testing.T) {
	mr, rdb := newRedis(t)
	budget := NewRedisBudget(rdb)
	budget.now = func() time.Time { return time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC) }
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		if ok, err := budget.Take(ctx, "demo", 2); err != nil || !ok {
			t.Fatalf("question %d: ok=%v err=%v", i, ok, err)
		}
	}
	if ok, _ := budget.Take(ctx, "demo", 2); ok {
		t.Fatal("the third question must be refused")
	}
	if err := budget.Reset(ctx, "demo"); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if ok, _ := budget.Take(ctx, "demo", 2); !ok {
		t.Error("after a graph reset the budget must start again")
	}
	if !mr.Exists("assist:demo:20261215") {
		t.Error("the new count must be written under the same day key")
	}
}

func TestRedisAnswerCache_RoundTrips(t *testing.T) {
	_, rdb := newRedis(t)
	cache := NewRedisCache(rdb, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx := context.Background()

	if _, ok := cache.Load(ctx, "u1", "f1"); ok {
		t.Error("an empty cache must report a miss")
	}
	cache.Save(ctx, "u1", "f1", models.AskResponse{Answer: "keep the 26th", Provider: "groq"})
	got, ok := cache.Load(ctx, "u1", "f1")
	if !ok || got.Answer != "keep the 26th" {
		t.Fatalf("got %+v, ok=%v", got, ok)
	}
	// A different graph fingerprint is a different key.
	if _, ok := cache.Load(ctx, "u1", "f2"); ok {
		t.Error("a changed graph must not read the old answer")
	}
}
