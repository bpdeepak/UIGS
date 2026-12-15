package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uigs/ingestion/internal/models"
	"github.com/uigs/ingestion/internal/repository"
	"github.com/uigs/pkg/auth"
	shared "github.com/uigs/pkg/models"
)

// fakeLinkDecisions mimics the primary key on (user_id, source_id, target_id).
type fakeLinkDecisions struct {
	mu       sync.Mutex
	answered map[string]bool
	events   []models.IngestionEvent
	messages []shared.QueueMessage
}

func (f *fakeLinkDecisions) CreateLinkDecision(_ context.Context, e *models.IngestionEvent, d shared.LinkDecision, msg []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e.UserID != knownUser {
		return repository.ErrUnknownUser
	}
	key := e.UserID + "|" + d.SourceID + "|" + d.TargetID
	if f.answered[key] {
		return repository.ErrAlreadyDecided
	}
	var qm shared.QueueMessage
	if err := json.Unmarshal(msg, &qm); err != nil {
		return err
	}
	f.answered[key] = true
	f.events = append(f.events, *e)
	f.messages = append(f.messages, qm)
	return nil
}

func newLinkRouter(t *testing.T) (*gin.Engine, *fakeLinkDecisions, *auth.ServiceKey, *countingKicker) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	key, err := auth.NewServiceKey(serviceSecret)
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeLinkDecisions{answered: map[string]bool{}}
	kicker := &countingKicker{}
	r := gin.New()
	r.POST("/internal/v1/link-decisions", auth.RequireService(key, nil), NewLinkDecisionHandler(store, kicker, quiet()).Record)
	return r, store, key, kicker
}

func postLink(r *gin.Engine, key *auth.ServiceKey, body any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/internal/v1/link-decisions", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if key != nil {
		key.Sign(req, raw, time.Now())
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func linkBody() map[string]any {
	return map[string]any{"user_id": knownUser, "source_id": "cred-a", "target_id": "cred-b", "confirmed": true}
}

func TestRecordLink_StoresEventAndQueuesIt(t *testing.T) {
	r, store, key, kicker := newLinkRouter(t)

	if w := postLink(r, key, linkBody()); w.Code != http.StatusCreated {
		t.Fatalf("status = %d (%s), want 201", w.Code, w.Body)
	}
	if len(store.events) != 1 || store.events[0].SourceType != shared.SourceTypeLink || store.events[0].UserID != knownUser {
		t.Fatalf("stored events = %+v", store.events)
	}
	msg := store.messages[0]
	if msg.SourceType != shared.SourceTypeLink || msg.Payload["source_id"] != "cred-a" || msg.Payload["confirmed"] != true {
		t.Errorf("queued message = %+v", msg)
	}
	if kicker.n != 1 {
		t.Errorf("relay kicked %d times, want 1", kicker.n)
	}
}

func TestRecordLink_OrdersThePairSoItHasOneRow(t *testing.T) {
	r, store, key, _ := newLinkRouter(t)

	reversed := linkBody()
	reversed["source_id"], reversed["target_id"] = "cred-b", "cred-a"
	if w := postLink(r, key, reversed); w.Code != http.StatusCreated {
		t.Fatalf("status = %d (%s)", w.Code, w.Body)
	}
	msg := store.messages[0]
	if msg.Payload["source_id"] != "cred-a" || msg.Payload["target_id"] != "cred-b" {
		t.Errorf("queued ids = %v-%v, want them sorted", msg.Payload["source_id"], msg.Payload["target_id"])
	}
	// The same pair the other way round is the same answer, not a second one.
	if w := postLink(r, key, linkBody()); w.Code != http.StatusConflict {
		t.Errorf("second answer: %d, want 409", w.Code)
	}
}

func TestRecordLink_Rejections(t *testing.T) {
	r, store, key, _ := newLinkRouter(t)
	with := func(k string, v any) map[string]any {
		b := linkBody()
		b[k] = v
		return b
	}
	tests := []struct {
		name   string
		key    *auth.ServiceKey
		body   any
		status int
	}{
		{"unsigned", nil, linkBody(), http.StatusUnauthorized},
		{"user id not a uuid", key, with("user_id", "bob"), http.StatusBadRequest},
		{"missing target", key, with("target_id", ""), http.StatusBadRequest},
		{"same credential twice", key, with("target_id", "cred-a"), http.StatusBadRequest},
		{"overlong id", key, with("source_id", string(bytes.Repeat([]byte("x"), 65))), http.StatusBadRequest},
		{"unknown user", key, with("user_id", "00000000-0000-4000-8000-000000000000"), http.StatusUnprocessableEntity},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if w := postLink(r, tc.key, tc.body); w.Code != tc.status {
				t.Errorf("status = %d (%s), want %d", w.Code, w.Body, tc.status)
			}
		})
	}
	if len(store.events) != 0 {
		t.Errorf("rejected requests stored %d events", len(store.events))
	}
}
