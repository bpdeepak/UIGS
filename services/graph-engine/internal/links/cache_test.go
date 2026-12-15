package links

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/uigs/graph-engine/internal/graph"
	"github.com/uigs/pkg/models"
)

func newRedisCache(t *testing.T) (*RedisCache, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return NewRedisCache(rdb, time.Hour, slog.New(slog.NewTextHandler(io.Discard, nil))), mr
}

func TestRedisCache_RoundTrips(t *testing.T) {
	c, _ := newRedisCache(t)
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Second)
	want := []graph.LinkSuggestion{{
		PairID: "p1", SourceID: "c1", TargetID: "c2", Score: 0.87,
		Contributions: []models.LinkContribution{{Feature: "email_match", Value: 1, Weight: 0.7}},
	}}

	c.Save(ctx, "u1", want, at)
	got, scoredAt, ok := c.Load(ctx, "u1")
	if !ok {
		t.Fatal("nothing was cached")
	}
	if len(got) != 1 || got[0].PairID != "p1" || got[0].Score != 0.87 || len(got[0].Contributions) != 1 {
		t.Errorf("got %+v", got)
	}
	if !scoredAt.Equal(at) {
		t.Errorf("scored at %v, want %v", scoredAt, at)
	}
}

func TestRedisCache_MissAndInvalidate(t *testing.T) {
	c, _ := newRedisCache(t)
	ctx := context.Background()
	if _, _, ok := c.Load(ctx, "nobody"); ok {
		t.Error("an empty cache must report a miss")
	}
	c.Save(ctx, "u1", []graph.LinkSuggestion{{PairID: "p1"}}, time.Now())
	c.Invalidate(ctx, "u1")
	if _, _, ok := c.Load(ctx, "u1"); ok {
		t.Error("Invalidate must drop the entry")
	}
}
