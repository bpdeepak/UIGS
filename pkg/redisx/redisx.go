// Package redisx holds the small Redis patterns UIGS services share.
package redisx

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// Connect parses a redis:// or rediss:// (TLS) URL and checks the server answers.
func Connect(ctx context.Context, url string) (*redis.Client, error) {
	opts, err := redis.ParseURL(url)
	if err != nil {
		return nil, fmt.Errorf("parsing REDIS_URL: %w", err)
	}
	client := redis.NewClient(opts)
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("pinging redis: %w", err)
	}
	return client, nil
}

// RateLimiter is a fixed-window counter: cheap (2 commands per check), which
// matters on a free tier billed per command.
type RateLimiter struct{ rdb redis.Cmdable }

// NewRateLimiter wraps a client.
func NewRateLimiter(rdb redis.Cmdable) *RateLimiter { return &RateLimiter{rdb: rdb} }

// Allow counts one hit for key and reports whether it is within limit per window.
func (l *RateLimiter) Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, error) {
	bucket := fmt.Sprintf("rl:%s:%d", key, time.Now().UnixNano()/int64(window))
	pipe := l.rdb.TxPipeline()
	incr := pipe.Incr(ctx, bucket)
	pipe.Expire(ctx, bucket, window)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, fmt.Errorf("rate limit %s: %w", key, err)
	}
	return incr.Val() <= int64(limit), nil
}

// Idempotency remembers which request key produced which result.
type Idempotency struct {
	rdb redis.Cmdable
	ttl time.Duration
}

// NewIdempotency keeps keys for ttl (24 h is typical).
func NewIdempotency(rdb redis.Cmdable, ttl time.Duration) *Idempotency {
	return &Idempotency{rdb: rdb, ttl: ttl}
}

const pending = "\x00pending"

// ErrInProgress means another request with the same key has not finished yet.
var ErrInProgress = errors.New("request with this idempotency key is in progress")

// Begin claims key. If it was already completed it returns the stored result;
// if a request holding it is still running it returns ErrInProgress.
func (i *Idempotency) Begin(ctx context.Context, key string) (existing string, err error) {
	ok, err := i.rdb.SetNX(ctx, "idem:"+key, pending, i.ttl).Result()
	if err != nil {
		return "", fmt.Errorf("claiming idempotency key: %w", err)
	}
	if ok {
		return "", nil
	}
	v, err := i.rdb.Get(ctx, "idem:"+key).Result()
	if errors.Is(err, redis.Nil) {
		return "", ErrInProgress // expired between the two calls; treat as busy
	}
	if err != nil {
		return "", fmt.Errorf("reading idempotency key: %w", err)
	}
	if v == pending {
		return "", ErrInProgress
	}
	return v, nil
}

// Complete stores the result for key.
func (i *Idempotency) Complete(ctx context.Context, key, result string) error {
	if err := i.rdb.Set(ctx, "idem:"+key, result, i.ttl).Err(); err != nil {
		return fmt.Errorf("storing idempotency result: %w", err)
	}
	return nil
}

// Abort releases key after a failure so the client can retry.
func (i *Idempotency) Abort(ctx context.Context, key string) error {
	if err := i.rdb.Del(ctx, "idem:"+key).Err(); err != nil {
		return fmt.Errorf("releasing idempotency key: %w", err)
	}
	return nil
}
