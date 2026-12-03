package outbox

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/uigs/ingestion/internal/repository"
)

// fakeStore models an outbox with `pending` rows and a publish function that may fail.
type fakeStore struct {
	mu      sync.Mutex
	pending int
	calls   int
}

func (f *fakeStore) PublishPending(ctx context.Context, limit int, publish repository.PublishFunc) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	n := 0
	for n < limit && f.pending > 0 {
		if err := publish(ctx, []byte("{}")); err != nil {
			return n, err
		}
		f.pending--
		n++
	}
	return n, nil
}

func (f *fakeStore) left() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pending
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestRunOnce_DrainsAcrossBatches(t *testing.T) {
	store := &fakeStore{pending: 120}
	r := NewRelay(store, func(context.Context, []byte) error { return nil }, quietLogger())

	n, err := r.RunOnce(context.Background())
	if err != nil || n != 120 || store.left() != 0 {
		t.Fatalf("RunOnce = %d, %v; left %d", n, err, store.left())
	}
	if store.calls != 3 { // 50 + 50 + 20
		t.Errorf("calls = %d, want 3", store.calls)
	}
}

func TestRun_RetriesUntilBrokerRecovers(t *testing.T) {
	store := &fakeStore{pending: 3}
	var mu sync.Mutex
	failuresLeft := 2
	publish := func(context.Context, []byte) error {
		mu.Lock()
		defer mu.Unlock()
		if failuresLeft > 0 {
			failuresLeft--
			return errors.New("broker down")
		}
		return nil
	}
	r := NewRelay(store, publish, quietLogger())
	r.maxBackoff = 10 * time.Millisecond // keep the test fast

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go r.Run(ctx) // Run sweeps on startup without needing a Kick

	for store.left() > 0 {
		if ctx.Err() != nil {
			t.Fatalf("outbox not drained; %d left", store.left())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestKick_NeverBlocks(t *testing.T) {
	r := NewRelay(&fakeStore{}, nil, quietLogger())
	done := make(chan struct{})
	go func() {
		for range 100 {
			r.Kick()
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Kick blocked with nobody running the relay")
	}
}
