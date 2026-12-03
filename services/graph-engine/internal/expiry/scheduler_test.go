package expiry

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

type fakeStore struct {
	expired  []string
	missing  map[string]bool
	failOnce map[string]bool
	active   []graph.ExpiringCredential
}

func (f *fakeStore) ExpireCredential(_ context.Context, id string) (bool, error) {
	if f.failOnce[id] {
		delete(f.failOnce, id)
		return false, errors.New("neo4j down")
	}
	if f.missing[id] {
		return false, nil
	}
	f.expired = append(f.expired, id)
	return true, nil
}

func (f *fakeStore) ExpiringCredentials(context.Context) ([]graph.ExpiringCredential, error) {
	return f.active, nil
}

var t0 = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

func newScheduler(t *testing.T, store *fakeStore) (*Scheduler, *[]string) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	var notified []string
	s := New(rdb, store, func(_ context.Context, userID string) { notified = append(notified, userID) },
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.now = func() time.Time { return t0 }
	return s, &notified
}

func TestTick_ExpiresOnlyDueCredentials(t *testing.T) {
	store := &fakeStore{}
	s, notified := newScheduler(t, store)
	ctx := context.Background()

	must(t, s.Schedule(ctx, "u1", "past", "2026-05-01T00:00:00Z"))
	must(t, s.Schedule(ctx, "u2", "future", "2027-01-01"))

	n, err := s.Tick(ctx)
	if err != nil || n != 1 {
		t.Fatalf("Tick = %d, %v; want 1", n, err)
	}
	if len(store.expired) != 1 || store.expired[0] != "past" {
		t.Errorf("expired %v, want [past]", store.expired)
	}
	if len(*notified) != 1 || (*notified)[0] != "u1" {
		t.Errorf("notified %v, want [u1]", *notified)
	}

	// A second tick at the same time finds nothing: the entry was popped.
	if n, _ := s.Tick(ctx); n != 0 {
		t.Errorf("second Tick expired %d, want 0", n)
	}
}

func TestTick_RequeuesOnStoreError(t *testing.T) {
	store := &fakeStore{failOnce: map[string]bool{"c1": true}}
	s, _ := newScheduler(t, store)
	ctx := context.Background()
	must(t, s.Schedule(ctx, "u1", "c1", "2026-01-01"))

	if n, _ := s.Tick(ctx); n != 0 {
		t.Fatalf("first Tick expired %d, want 0 (store failed)", n)
	}
	s.now = func() time.Time { return t0.Add(2 * s.interval) }
	if n, _ := s.Tick(ctx); n != 1 {
		t.Errorf("retry Tick expired %d, want 1", n)
	}
}

func TestTick_SkipsCredentialsGoneFromGraph(t *testing.T) {
	store := &fakeStore{missing: map[string]bool{"gone": true}}
	s, notified := newScheduler(t, store)
	ctx := context.Background()
	must(t, s.Schedule(ctx, "u1", "gone", "2026-01-01"))

	if n, err := s.Tick(ctx); err != nil || n != 0 || len(*notified) != 0 {
		t.Errorf("Tick = %d, %v, notified %v; want nothing", n, err, *notified)
	}
}

func TestReconcile_QueuesValidAndSkipsBadDates(t *testing.T) {
	store := &fakeStore{active: []graph.ExpiringCredential{
		{UserID: "u1", CredentialID: "c1", ExpirationDate: "2026-01-01"},
		{UserID: "u1", CredentialID: "c2", ExpirationDate: "not a date"},
	}}
	s, _ := newScheduler(t, store)
	ctx := context.Background()

	n, err := s.Reconcile(ctx)
	if err != nil || n != 1 {
		t.Fatalf("Reconcile = %d, %v; want 1", n, err)
	}
	if n, _ := s.Tick(ctx); n != 1 {
		t.Errorf("Tick after reconcile expired %d, want 1", n)
	}
}

func TestParseExpiration(t *testing.T) {
	tests := []struct {
		in   string
		want time.Time
		ok   bool
	}{
		{"2026-06-01T10:00:00Z", time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC), true},
		{"2026-06-01T10:00:00", time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC), true},
		{"2026-06-01", time.Date(2026, 6, 2, 0, 0, 0, 0, time.UTC), true},
		{"June 2026", time.Time{}, false},
	}
	for _, tc := range tests {
		got, err := ParseExpiration(tc.in)
		if (err == nil) != tc.ok || !got.Equal(tc.want) {
			t.Errorf("ParseExpiration(%q) = %v, %v; want %v ok=%v", tc.in, got, err, tc.want, tc.ok)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
