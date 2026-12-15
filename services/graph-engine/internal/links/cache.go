package links

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/uigs/graph-engine/internal/graph"
)

// CacheTTL is how long an answer stays readable. It is much longer than the fresh
// window: a stale list is still better than an empty panel while the scorer sleeps.
const CacheTTL = 24 * time.Hour

// entry is what sits in Redis: the suggestions and when they were scored.
type entry struct {
	Suggestions []graph.LinkSuggestion `json:"suggestions"`
	ScoredAt    time.Time              `json:"scored_at"`
}

// RedisCache keeps the last suggestion list per user.
type RedisCache struct {
	rdb    redis.Cmdable
	ttl    time.Duration
	logger *slog.Logger
}

// NewRedisCache returns a cache whose entries expire after ttl.
func NewRedisCache(rdb redis.Cmdable, ttl time.Duration, logger *slog.Logger) *RedisCache {
	if ttl <= 0 {
		ttl = CacheTTL
	}
	return &RedisCache{rdb: rdb, ttl: ttl, logger: logger}
}

// Load returns the cached suggestions and when they were scored. Redis trouble is
// logged and reported as a miss: the cache only ever saves work.
func (c *RedisCache) Load(ctx context.Context, userID string) ([]graph.LinkSuggestion, time.Time, bool) {
	raw, err := c.rdb.Get(ctx, cacheKey(userID)).Bytes()
	if err != nil {
		if !errors.Is(err, redis.Nil) {
			c.logger.Warn("link suggestion cache read failed", "user_id", userID, "error", err)
		}
		return nil, time.Time{}, false
	}
	var got entry
	if err := json.Unmarshal(raw, &got); err != nil {
		c.logger.Warn("discarding unreadable link suggestion cache entry", "user_id", userID)
		return nil, time.Time{}, false
	}
	return got.Suggestions, got.ScoredAt, true
}

// Save stores the suggestions, replacing the previous list for that user.
func (c *RedisCache) Save(ctx context.Context, userID string, suggestions []graph.LinkSuggestion, at time.Time) {
	raw, err := json.Marshal(entry{Suggestions: suggestions, ScoredAt: at})
	if err != nil {
		c.logger.Warn("link suggestion cache encode failed", "user_id", userID, "error", err)
		return
	}
	if err := c.rdb.Set(ctx, cacheKey(userID), raw, c.ttl).Err(); err != nil {
		c.logger.Warn("link suggestion cache write failed", "user_id", userID, "error", err)
	}
}

// Invalidate forgets the user's suggestions.
func (c *RedisCache) Invalidate(ctx context.Context, userID string) {
	if err := c.rdb.Del(ctx, cacheKey(userID)).Err(); err != nil {
		c.logger.Warn("link suggestion cache invalidation failed", "user_id", userID, "error", err)
	}
}

func cacheKey(userID string) string { return "links:" + userID }
