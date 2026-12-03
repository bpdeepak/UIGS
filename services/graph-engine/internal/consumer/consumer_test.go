package consumer

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

func TestRouteFailure(t *testing.T) {
	tests := []struct {
		name      string
		permanent bool
		retries   int
		want      string
	}{
		{"transient first failure retries", false, 0, Queue},
		{"transient below limit retries", false, 2, Queue},
		{"transient at limit dead-letters", false, 3, DeadLetterQueue},
		{"permanent dead-letters immediately", true, 0, DeadLetterQueue},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := routeFailure(tc.permanent, tc.retries, 3); got != tc.want {
				t.Errorf("routeFailure = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRetryDelay(t *testing.T) {
	tests := []struct {
		retries int
		want    time.Duration
	}{
		{0, time.Second}, {1, 2 * time.Second}, {2, 4 * time.Second}, {4, 16 * time.Second}, {5, 30 * time.Second}, {40, 30 * time.Second},
	}
	for _, tc := range tests {
		if got := retryDelay(tc.retries); got != tc.want {
			t.Errorf("retryDelay(%d) = %v, want %v", tc.retries, got, tc.want)
		}
	}
}

func TestRetryCount(t *testing.T) {
	tests := []struct {
		name string
		h    amqp.Table
		want int
	}{
		{"no headers", nil, 0},
		{"int32 from our publisher", amqp.Table{retryHeader: int32(2)}, 2},
		{"int64 from another client", amqp.Table{retryHeader: int64(3)}, 3},
		{"garbage", amqp.Table{retryHeader: "x"}, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := retryCount(tc.h); got != tc.want {
				t.Errorf("retryCount = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestIsDecodeError(t *testing.T) {
	var v struct{ N int }
	syntaxErr := json.Unmarshal([]byte("{not json"), &v)
	typeErr := json.Unmarshal([]byte(`{"N":"x"}`), &v)

	if !isDecodeError(syntaxErr) || !isDecodeError(fmt.Errorf("wrapped: %w", typeErr)) {
		t.Error("JSON errors should be treated as permanent")
	}
	if isDecodeError(fmt.Errorf("neo4j unavailable")) {
		t.Error("ordinary errors must not be treated as decode errors")
	}
}
