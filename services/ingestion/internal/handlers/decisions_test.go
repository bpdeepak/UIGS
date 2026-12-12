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

const (
	serviceSecret = "internal-service-secret-0123456789abcdef"
	knownUser     = "4f0e6a8e-7f55-4c55-9a3c-2a0d6f1d9b11"
)

// fakeDecisions mimics the primary key on (user_id, conflict_id).
type fakeDecisions struct {
	mu       sync.Mutex
	decided  map[string]bool
	events   []models.IngestionEvent
	messages []shared.QueueMessage
}

func (f *fakeDecisions) CreateDecision(_ context.Context, e *models.IngestionEvent, d shared.Decision, msg []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e.UserID != knownUser {
		return repository.ErrUnknownUser
	}
	key := e.UserID + "|" + d.ConflictID
	if f.decided[key] {
		return repository.ErrAlreadyDecided
	}
	var qm shared.QueueMessage
	if err := json.Unmarshal(msg, &qm); err != nil {
		return err
	}
	f.decided[key] = true
	f.events = append(f.events, *e)
	f.messages = append(f.messages, qm)
	return nil
}

func newDecisionRouter(t *testing.T) (*gin.Engine, *fakeDecisions, *auth.ServiceKey, *countingKicker) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	key, err := auth.NewServiceKey(serviceSecret)
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeDecisions{decided: map[string]bool{}}
	kicker := &countingKicker{}
	r := gin.New()
	r.POST("/internal/v1/decisions", auth.RequireService(key, nil), NewDecisionHandler(store, kicker, quiet()).Record)
	return r, store, key, kicker
}

func postDecision(r *gin.Engine, key *auth.ServiceKey, body any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/internal/v1/decisions", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if key != nil {
		key.Sign(req, raw, time.Now())
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func decisionBody() map[string]string {
	return map[string]string{
		"user_id": knownUser, "conflict_id": "conf-1",
		"claim_a_id": "claim-a", "claim_b_id": "claim-b", "preferred_claim_id": "claim-b",
	}
}

func TestRecordDecision_StoresEventAndQueuesIt(t *testing.T) {
	r, store, key, kicker := newDecisionRouter(t)

	w := postDecision(r, key, decisionBody())
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d (%s), want 201", w.Code, w.Body)
	}
	if len(store.events) != 1 || store.events[0].SourceType != shared.SourceTypeDecision || store.events[0].UserID != knownUser {
		t.Fatalf("stored events = %+v", store.events)
	}
	msg := store.messages[0]
	if msg.SourceType != shared.SourceTypeDecision || msg.Payload["conflict_id"] != "conf-1" || msg.Payload["preferred_claim_id"] != "claim-b" {
		t.Errorf("queued message = %+v", msg)
	}
	if kicker.n != 1 {
		t.Errorf("relay kicked %d times, want 1", kicker.n)
	}
}

func TestRecordDecision_SecondDecisionConflicts(t *testing.T) {
	r, store, key, _ := newDecisionRouter(t)
	if w := postDecision(r, key, decisionBody()); w.Code != http.StatusCreated {
		t.Fatalf("first decision: %d", w.Code)
	}
	other := decisionBody()
	other["preferred_claim_id"] = "claim-a"
	if w := postDecision(r, key, other); w.Code != http.StatusConflict {
		t.Errorf("second decision: %d, want 409", w.Code)
	}
	if len(store.events) != 1 {
		t.Errorf("%d events stored, want 1", len(store.events))
	}
}

func TestRecordDecision_Rejections(t *testing.T) {
	r, store, key, _ := newDecisionRouter(t)
	with := func(k, v string) map[string]string {
		b := decisionBody()
		b[k] = v
		return b
	}
	tests := []struct {
		name   string
		key    *auth.ServiceKey
		body   any
		status int
	}{
		{"unsigned", nil, decisionBody(), http.StatusUnauthorized},
		{"user id not a uuid", key, with("user_id", "bob"), http.StatusBadRequest},
		{"missing conflict id", key, with("conflict_id", ""), http.StatusBadRequest},
		{"preferred claim outside the conflict", key, with("preferred_claim_id", "claim-c"), http.StatusBadRequest},
		{"overlong id", key, with("claim_a_id", string(bytes.Repeat([]byte("x"), 65))), http.StatusBadRequest},
		{"unknown user", key, with("user_id", "00000000-0000-4000-8000-000000000000"), http.StatusUnprocessableEntity},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if w := postDecision(r, tc.key, tc.body); w.Code != tc.status {
				t.Errorf("status = %d (%s), want %d", w.Code, w.Body, tc.status)
			}
		})
	}
	if len(store.events) != 0 {
		t.Errorf("rejected requests stored %d events", len(store.events))
	}
}
