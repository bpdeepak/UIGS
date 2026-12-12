package live

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uigs/pkg/auth"
)

func TestHub_NotifiesOnlyThatUser(t *testing.T) {
	hub := NewHub(2)
	a, closeA, _ := hub.Subscribe("a")
	defer closeA()
	b, closeB, _ := hub.Subscribe("b")
	defer closeB()

	hub.Notify("a")
	hub.Notify("a") // collapses into the pending one instead of blocking
	select {
	case <-a:
	default:
		t.Fatal("subscriber of a was not notified")
	}
	select {
	case <-b:
		t.Fatal("subscriber of b was notified of a's change")
	default:
	}
}

func TestHub_LimitsStreamsPerUser(t *testing.T) {
	hub := NewHub(1)
	_, unsubscribe, err := hub.Subscribe("a")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := hub.Subscribe("a"); err != ErrTooManyStreams {
		t.Fatalf("second stream: err = %v, want ErrTooManyStreams", err)
	}
	unsubscribe()
	unsubscribe() // closing twice is harmless
	if _, _, err := hub.Subscribe("a"); err != nil {
		t.Fatalf("after closing: %v", err)
	}
}

func TestStream_SendsGraphEvents(t *testing.T) {
	gin.SetMode(gin.TestMode)
	hub := NewHub(2)
	r := gin.New()
	r.GET("/events", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithUserID(c.Request.Context(), "a"))
	}, Stream(hub, StreamOptions{Heartbeat: time.Hour, MaxAge: time.Minute}))
	srv := httptest.NewServer(r)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type = %q", ct)
	}

	lines := bufio.NewScanner(resp.Body)
	next := func(want string) {
		t.Helper()
		for lines.Scan() {
			if strings.HasPrefix(lines.Text(), "event: ") {
				if got := strings.TrimPrefix(lines.Text(), "event: "); got != want {
					t.Fatalf("event = %q, want %q", got, want)
				}
				return
			}
		}
		t.Fatalf("stream ended before %q: %v", want, lines.Err())
	}
	next("ready")
	hub.Notify("b")
	hub.Notify("a")
	next("graph")
}

func TestStream_RequiresAUser(t *testing.T) {
	r := gin.New()
	r.GET("/events", Stream(NewHub(1), StreamOptions{Heartbeat: time.Hour, MaxAge: time.Minute}))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/events", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
}
