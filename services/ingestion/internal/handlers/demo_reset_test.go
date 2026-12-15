package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uigs/pkg/auth"
	shared "github.com/uigs/pkg/models"
)

const demoUser = "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11"

// fakeDecidedLinks stands in for the stored answers a reset carries back.
type fakeDecidedLinks struct {
	decisions []shared.LinkDecision
	err       error
	asked     int
}

func (f *fakeDecidedLinks) ListLinkDecisions(context.Context, string) ([]shared.LinkDecision, error) {
	f.asked++
	return f.decisions, f.err
}

func newResetRouter(t *testing.T) (*gin.Engine, *fakeEvents, *auth.ServiceKey, *countingKicker) {
	return newResetRouterWith(t, &fakeDecidedLinks{})
}

func newResetRouterWith(t *testing.T, links *fakeDecidedLinks) (*gin.Engine, *fakeEvents, *auth.ServiceKey, *countingKicker) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	key, err := auth.NewServiceKey(serviceSecret)
	if err != nil {
		t.Fatal(err)
	}
	events, kicker := newFakeEvents(), &countingKicker{}
	r := gin.New()
	r.POST("/internal/v1/demo/reset", auth.RequireService(key, nil), NewDemoResetHandler(events, links, kicker, demoUser, quiet()).Reset)
	return r, events, key, kicker
}

func postReset(r *gin.Engine, key *auth.ServiceKey, raw string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/internal/v1/demo/reset", strings.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if key != nil {
		key.Sign(req, []byte(raw), time.Now())
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestDemoReset_QueuesOneResetForTheDemoUser(t *testing.T) {
	r, events, key, kicker := newResetRouter(t)
	w := postReset(r, key, `{"credentials": [{"type": ["VerifiableCredential"], "n": 1}, {"type": ["VerifiableCredential"], "n": 2}]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if len(events.events) != 1 || len(events.outbox) != 1 || kicker.n != 1 {
		t.Fatalf("stored %d events, %d outbox rows, %d kicks; want 1 each", len(events.events), len(events.outbox), kicker.n)
	}

	var msg shared.QueueMessage
	if err := json.Unmarshal(events.outbox[0], &msg); err != nil {
		t.Fatal(err)
	}
	if msg.UserID != demoUser || msg.SourceType != shared.SourceTypeReset {
		t.Fatalf("queued %s for %s, want RESET for the demo user", msg.SourceType, msg.UserID)
	}
	stored := events.events[msg.EventID]
	if stored.SourceType != shared.SourceTypeReset || stored.UserID != demoUser {
		t.Fatalf("audit event is %s for %s", stored.SourceType, stored.UserID)
	}
	// Replay rebuilds from the audit log, so the stored payload must carry the same event ids as the queued one.
	var fromLog, fromQueue shared.Reset
	if err := json.Unmarshal(stored.RawPayload, &fromLog); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(msg.Payload)
	if err := json.Unmarshal(raw, &fromQueue); err != nil {
		t.Fatal(err)
	}
	if len(fromLog.Credentials) != 2 || fromLog.Credentials[0].EventID == "" ||
		fromLog.Credentials[0].EventID == fromLog.Credentials[1].EventID ||
		fromLog.Credentials[1].EventID != fromQueue.Credentials[1].EventID {
		t.Fatalf("credential event ids: log %+v, queue %+v", fromLog.Credentials, fromQueue.Credentials)
	}
	if fromQueue.Credentials[1].Payload["n"] != float64(2) {
		t.Errorf("credential order or payload lost: %+v", fromQueue.Credentials[1].Payload)
	}
}

func TestDemoReset_Rejections(t *testing.T) {
	many := `{"credentials": [` + strings.TrimSuffix(strings.Repeat(`{"a":1},`, maxResetCredentials+1), ",") + `]}`
	tests := []struct {
		name   string
		signed bool
		body   string
		want   int
	}{
		{"unsigned", false, `{"credentials": []}`, http.StatusUnauthorized},
		{"no credentials field", true, `{}`, http.StatusBadRequest},
		{"credential that is not an object", true, `{"credentials": ["x"]}`, http.StatusBadRequest},
		{"too many credentials", true, many, http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, events, key, _ := newResetRouter(t)
			if !tc.signed {
				key = nil
			}
			if w := postReset(r, key, tc.body); w.Code != tc.want {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.want, w.Body)
			}
			if len(events.events) != 0 {
				t.Error("a rejected reset was stored")
			}
		})
	}
}

func TestDemoReset_CarriesTheAnswersAlreadyGiven(t *testing.T) {
	links := &fakeDecidedLinks{decisions: []shared.LinkDecision{
		{SourceID: "cred-a", TargetID: "cred-b", Confirmed: true},
		{SourceID: "cred-a", TargetID: "cred-c", Confirmed: false},
	}}
	r, events, key, _ := newResetRouterWith(t, links)
	w := postReset(r, key, `{"credentials": [{"n": 1}, {"n": 2}, {"n": 3}]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if links.asked != 1 {
		t.Errorf("listed decisions %d times, want 1", links.asked)
	}
	var msg shared.QueueMessage
	if err := json.Unmarshal(events.outbox[0], &msg); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(msg.Payload)
	if err != nil {
		t.Fatal(err)
	}
	var reset shared.Reset
	if err := json.Unmarshal(raw, &reset); err != nil {
		t.Fatal(err)
	}
	if len(reset.Links) != 2 || !reset.Links[0].Confirmed || reset.Links[1].Confirmed {
		t.Fatalf("reset carried %+v, want both recorded answers", reset.Links)
	}
}

func TestDemoReset_FailsRatherThanDropTheAnswers(t *testing.T) {
	links := &fakeDecidedLinks{err: errors.New("database down")}
	r, events, key, _ := newResetRouterWith(t, links)
	w := postReset(r, key, `{"credentials": [{"n": 1}]}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if len(events.events) != 0 {
		t.Error("a reset that cannot carry the answers must not be recorded: the graph would come back with the pairs unanswered")
	}
}
