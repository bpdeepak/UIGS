package cache

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/uigs/graph-engine/internal/graph"
)

func newCache(t *testing.T) (*GraphCache, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return New(rdb, time.Minute, slog.New(slog.NewTextHandler(io.Discard, nil))), mr
}

type countingLoader struct {
	calls int
	graph graph.UserGraph
}

func (l *countingLoader) load(context.Context) (graph.UserGraph, error) {
	l.calls++
	return l.graph, nil
}

func sampleGraph(value string) graph.UserGraph {
	return graph.UserGraph{
		Nodes: []graph.Node{{ID: "c1", Type: "Claim", Properties: map[string]any{"value": value}}},
		Edges: []graph.Edge{},
	}
}

func TestLoad_CachesUntilInvalidated(t *testing.T) {
	c, _ := newCache(t)
	ctx := context.Background()
	loader := &countingLoader{graph: sampleGraph("v1")}

	for range 3 {
		g, err := c.Load(ctx, "u1", loader.load)
		if err != nil || g.Nodes[0].Properties["value"] != "v1" {
			t.Fatalf("Load = %v, %v", g, err)
		}
	}
	if loader.calls != 1 {
		t.Fatalf("loader called %d times, want 1", loader.calls)
	}

	c.Invalidate(ctx, "u1")
	loader.graph = sampleGraph("v2")
	g, _ := c.Load(ctx, "u1", loader.load)
	if loader.calls != 2 || g.Nodes[0].Properties["value"] != "v2" {
		t.Errorf("after invalidate: calls=%d value=%v", loader.calls, g.Nodes[0].Properties["value"])
	}
}

func TestLoad_SlowReaderCannotRestoreStaleGraph(t *testing.T) {
	c, _ := newCache(t)
	ctx := context.Background()

	// The reader loads the old graph; an apply invalidates before the reader stores it.
	_, err := c.Load(ctx, "u1", func(context.Context) (graph.UserGraph, error) {
		c.Invalidate(ctx, "u1")
		return sampleGraph("stale"), nil
	})
	if err != nil {
		t.Fatal(err)
	}

	fresh := &countingLoader{graph: sampleGraph("fresh")}
	g, _ := c.Load(ctx, "u1", fresh.load)
	if fresh.calls != 1 || g.Nodes[0].Properties["value"] != "fresh" {
		t.Errorf("got %v from cache, want a fresh load", g.Nodes[0].Properties["value"])
	}
}

func TestLoad_UsersAreSeparate(t *testing.T) {
	c, _ := newCache(t)
	ctx := context.Background()
	a := &countingLoader{graph: sampleGraph("a")}
	b := &countingLoader{graph: sampleGraph("b")}

	_, _ = c.Load(ctx, "ua", a.load)
	g, _ := c.Load(ctx, "ub", b.load)
	if g.Nodes[0].Properties["value"] != "b" {
		t.Errorf("user b got %v", g.Nodes[0].Properties["value"])
	}
}

func TestLoad_FallsBackWhenRedisIsDown(t *testing.T) {
	c, mr := newCache(t)
	mr.Close()
	loader := &countingLoader{graph: sampleGraph("v1")}

	g, err := c.Load(context.Background(), "u1", loader.load)
	if err != nil || g.Nodes[0].Properties["value"] != "v1" {
		t.Fatalf("Load = %v, %v; want the loader's graph", g, err)
	}
	c.Invalidate(context.Background(), "u1") // must not panic
}

func TestLoad_DoesNotCacheErrors(t *testing.T) {
	c, _ := newCache(t)
	ctx := context.Background()
	boom := errors.New("neo4j down")

	if _, err := c.Load(ctx, "u1", func(context.Context) (graph.UserGraph, error) {
		return graph.UserGraph{}, boom
	}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	loader := &countingLoader{graph: sampleGraph("ok")}
	_, _ = c.Load(ctx, "u1", loader.load)
	if loader.calls != 1 {
		t.Error("a failed load must not be cached")
	}
}
