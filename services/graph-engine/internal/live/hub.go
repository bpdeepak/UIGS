// Package live tells open browser tabs when a user's graph changes, over Server-Sent Events.
package live

import (
	"errors"
	"sync"
)

// ErrTooManyStreams caps open streams per user so one account can't hold unbounded connections.
var ErrTooManyStreams = errors.New("too many live streams for this user")

// Hub fans graph changes out to the streams open in this process.
// The queue consumer and the HTTP server share the process, so every change passes through it.
type Hub struct {
	mu      sync.Mutex
	streams map[string]map[chan struct{}]struct{}
	perUser int
}

// NewHub allows at most perUser open streams for each user.
func NewHub(perUser int) *Hub {
	return &Hub{streams: map[string]map[chan struct{}]struct{}{}, perUser: perUser}
}

// Subscribe returns a channel that receives a value after each change, and a function to close it.
func (h *Hub) Subscribe(userID string) (<-chan struct{}, func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.streams[userID]) >= h.perUser {
		return nil, nil, ErrTooManyStreams
	}
	ch := make(chan struct{}, 1)
	if h.streams[userID] == nil {
		h.streams[userID] = map[chan struct{}]struct{}{}
	}
	h.streams[userID][ch] = struct{}{}
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			delete(h.streams[userID], ch)
			if len(h.streams[userID]) == 0 {
				delete(h.streams, userID)
			}
		})
	}, nil
}

// Notify marks the user's graph changed. It never blocks: changes that arrive
// while a stream still has one pending collapse into that one.
func (h *Hub) Notify(userID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.streams[userID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
