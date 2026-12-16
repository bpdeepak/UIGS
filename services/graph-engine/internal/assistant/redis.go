package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/uigs/pkg/models"
)

// AnswerTTL bounds how long an answer is reused. The cache key carries a
// fingerprint of the graph, so a changed graph is a cache miss, not a stale answer.
const AnswerTTL = 6 * time.Hour

// RedisBudget counts questions per user per day.
type RedisBudget struct {
	rdb redis.Cmdable
	now func() time.Time
}

// NewRedisBudget returns a budget backed by Redis.
func NewRedisBudget(rdb redis.Cmdable) *RedisBudget {
	return &RedisBudget{rdb: rdb, now: time.Now}
}

// Take charges one question and reports whether the caller is still within limit.
func (b *RedisBudget) Take(ctx context.Context, userID string, limit int) (bool, error) {
	key := quotaKey(userID, b.now())
	pipe := b.rdb.TxPipeline()
	count := pipe.Incr(ctx, key)
	// A little over a day, so the key outlives the day it counts and then goes.
	pipe.Expire(ctx, key, 25*time.Hour)
	if _, err := pipe.Exec(ctx); err != nil {
		return true, err
	}
	return count.Val() <= int64(limit), nil
}

// Reset clears the questions counted for userID today.
//
// The demo account is rebuilt every night, and its question budget is one counter
// shared by every visitor. Leaving the counter behind meant a freshly reset demo
// could greet the first visitor of the day with "today's question budget is spent".
func (b *RedisBudget) Reset(ctx context.Context, userID string) error {
	return b.rdb.Del(ctx, quotaKey(userID, b.now())).Err()
}

// quotaKey is the per-user, per-UTC-day counter.
func quotaKey(userID string, now time.Time) string {
	return "assist:" + userID + ":" + now.UTC().Format("20060102")
}

// RedisCache keeps answers by question and graph fingerprint.
type RedisCache struct {
	rdb    redis.Cmdable
	logger *slog.Logger
}

// NewRedisCache returns an answer cache.
func NewRedisCache(rdb redis.Cmdable, logger *slog.Logger) *RedisCache {
	return &RedisCache{rdb: rdb, logger: logger}
}

// Load returns a cached answer, if there is one.
func (c *RedisCache) Load(ctx context.Context, userID, fingerprint string) (models.AskResponse, bool) {
	raw, err := c.rdb.Get(ctx, answerKey(userID, fingerprint)).Bytes()
	if err != nil {
		if !errors.Is(err, redis.Nil) {
			c.logger.Warn("assistant answer cache read failed", "user_id", userID, "error", err)
		}
		return models.AskResponse{}, false
	}
	var answer models.AskResponse
	if err := json.Unmarshal(raw, &answer); err != nil {
		c.logger.Warn("discarding unreadable assistant answer", "user_id", userID)
		return models.AskResponse{}, false
	}
	return answer, true
}

// Save stores an answer.
func (c *RedisCache) Save(ctx context.Context, userID, fingerprint string, answer models.AskResponse) {
	raw, err := json.Marshal(answer)
	if err != nil {
		c.logger.Warn("assistant answer cache encode failed", "user_id", userID, "error", err)
		return
	}
	if err := c.rdb.Set(ctx, answerKey(userID, fingerprint), raw, AnswerTTL).Err(); err != nil {
		c.logger.Warn("assistant answer cache write failed", "user_id", userID, "error", err)
	}
}

func answerKey(userID, fingerprint string) string {
	return "assist:" + userID + ":q:" + fingerprint
}
