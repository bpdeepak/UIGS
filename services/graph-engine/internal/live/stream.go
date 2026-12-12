package live

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uigs/pkg/auth"
)

// StreamOptions tune the event stream.
type StreamOptions struct {
	// Heartbeat keeps proxies from closing an idle connection and lets the browser spot a dead one.
	Heartbeat time.Duration
	// MaxAge ends the stream so the browser reconnects and its session is checked again.
	MaxAge time.Duration
}

// Stream serves GET /events: a "graph" event each time the caller's graph changes.
func Stream(hub *Hub, opts StreamOptions) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := auth.UserID(c.Request.Context())
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
			return
		}
		changes, unsubscribe, err := hub.Subscribe(userID)
		if errors.Is(err, ErrTooManyStreams) {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": err.Error()})
			return
		}
		defer unsubscribe()

		w := c.Writer
		h := w.Header()
		h.Set("Content-Type", "text/event-stream")
		h.Set("Cache-Control", "no-store, no-transform") // no-transform: proxies must not gzip, which buffers events
		h.Set("X-Accel-Buffering", "no")                 // proxies must pass each event through at once
		rc := http.NewResponseController(w)
		// The server's WriteTimeout would end the stream; each write sets its own deadline.
		send := func(frame string) bool {
			if err := rc.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
				return false
			}
			if _, err := fmt.Fprint(w, frame); err != nil {
				return false
			}
			return rc.Flush() == nil
		}

		w.WriteHeader(http.StatusOK)
		if !send("retry: 5000\nevent: ready\ndata: {}\n\n") {
			return
		}
		heartbeat := time.NewTicker(opts.Heartbeat)
		defer heartbeat.Stop()
		end := time.After(opts.MaxAge)
		for {
			select {
			case <-c.Request.Context().Done():
				return
			case <-end:
				return
			case <-heartbeat.C:
				// A named event, not a comment: EventSource hides comments, and the page watches for silence.
				if !send("event: ping\ndata: {}\n\n") {
					return
				}
			case <-changes:
				if !send("event: graph\ndata: {}\n\n") {
					return
				}
			}
		}
	}
}
