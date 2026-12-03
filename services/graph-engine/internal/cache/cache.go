// Package cache keeps recently read identity graphs in Redis.
package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/uigs/graph-engine/internal/graph"
)

// versionTTL only bounds memory; it is far longer than any cached graph lives.
const versionTTL = 30 * 24 * time.Hour

// GraphCache is a read-through cache of graph.UserGraph values.
//
// Invalidate bumps a per-user version that is part of the cache key. A reader
// that loaded from Neo4j before an invalidation stores under the old version,
// which nobody reads again, so it cannot put a stale graph back.
type GraphCache struct {
	rdb    redis.Cmdable
	ttl    time.Duration
	logger *slog.Logger
}

// New returns a cache whose entries live for ttl.
func New(rdb redis.Cmdable, ttl time.Duration, logger *slog.Logger) *GraphCache {
	return &GraphCache{rdb: rdb, ttl: ttl, logger: logger}
}

// Load returns the cached graph, or calls load and caches its result. Redis
// errors are logged and fall through to load, so an outage only costs speed.
func (c *GraphCache) Load(ctx context.Context, userID string, load func(context.Context) (graph.UserGraph, error)) (graph.UserGraph, error) {
	version, err := c.rdb.Get(ctx, versionKey(userID)).Int64()
	if err != nil && !errors.Is(err, redis.Nil) {
		c.logger.Warn("graph cache unavailable", "error", err)
		return load(ctx)
	}
	key := graphKey(userID, version)

	raw, err := c.rdb.Get(ctx, key).Bytes()
	switch {
	case err == nil:
		var g graph.UserGraph
		if jsonErr := json.Unmarshal(raw, &g); jsonErr == nil {
			return g, nil
		}
		c.logger.Warn("discarding unreadable cache entry", "key", key)
	case !errors.Is(err, redis.Nil):
		c.logger.Warn("graph cache read failed", "error", err)
	}

	g, err := load(ctx)
	if err != nil {
		return g, err
	}
	if raw, err := json.Marshal(g); err != nil {
		c.logger.Warn("graph cache encode failed", "error", err)
	} else if err := c.rdb.Set(ctx, key, raw, c.ttl).Err(); err != nil {
		c.logger.Warn("graph cache write failed", "error", err)
	}
	return g, nil
}

// Invalidate makes every cached graph of the user unreachable.
func (c *GraphCache) Invalidate(ctx context.Context, userID string) {
	pipe := c.rdb.TxPipeline()
	pipe.Incr(ctx, versionKey(userID))
	pipe.Expire(ctx, versionKey(userID), versionTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		// The entry still expires after ttl, so the worst case is a briefly stale view.
		c.logger.Warn("graph cache invalidation failed", "user_id", userID, "error", err)
	}
}

func versionKey(userID string) string { return "graphver:" + userID }

func graphKey(userID string, version int64) string {
	return fmt.Sprintf("graph:%s:%d", userID, version)
}
