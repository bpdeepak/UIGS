package intelclient

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/uigs/pkg/auth"
	"github.com/uigs/pkg/models"
)

const secret = "internal-service-secret-0123456789abcdef"

// intelligenceStub verifies the signature the way the Python service does and answers
// with status and body.
func intelligenceStub(t *testing.T, status int, body any) (*httptest.Server, *map[string]any, *string) {
	t.Helper()
	key, err := auth.NewServiceKey(secret)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]any{}
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if key.Verify(r, raw, time.Now()) != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		path = r.URL.Path
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Errorf("decoding body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if body != nil {
			_ = json.NewEncoder(w).Encode(body)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &got, &path
}

func newClient(t *testing.T, baseURL, key string) *Client {
	t.Helper()
	c, err := NewClient(baseURL, key)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestScore(t *testing.T) {
	srv, got, path := intelligenceStub(t, http.StatusOK, ScoreResult{
		Model:     "xgboost",
		Threshold: 0.6,
		Scores:    []models.LinkScore{{PairID: "p1", Score: 0.91, AboveThreshold: true}},
	})
	pairs := []models.LinkPair{{PairID: "p1", Left: models.LinkSide{Attributes: map[string]string{"email": "a@b.c"}}}}

	result, err := newClient(t, srv.URL, secret).Score(context.Background(), pairs, 0.6)
	if err != nil {
		t.Fatalf("Score: %v", err)
	}
	if *path != "/v1/links/score" {
		t.Errorf("path = %s", *path)
	}
	if len(result.Scores) != 1 || result.Scores[0].Score != 0.91 || result.Model != "xgboost" {
		t.Errorf("result = %+v", result)
	}
	if (*got)["threshold"] != 0.6 {
		t.Errorf("threshold sent = %v", (*got)["threshold"])
	}
}

func TestAsk_MapsTheStatesTheDashboardShows(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		wantErr error
	}{
		{"rate limited", http.StatusTooManyRequests, ErrAssistantBusy},
		{"no model configured", http.StatusServiceUnavailable, ErrAssistantDisabled},
		{"broken", http.StatusInternalServerError, errUnexpectedStatus},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv, _, _ := intelligenceStub(t, tc.status, nil)
			_, err := newClient(t, srv.URL, secret).Ask(context.Background(), models.AskRequest{Question: "why?"})
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestAsk_ReturnsTheAnswer(t *testing.T) {
	srv, got, _ := intelligenceStub(t, http.StatusOK, models.AskResponse{
		Answer: "Keep the newer date.", Provider: "groq",
		Proposals: []models.LinkProposal{{Kind: "resolve_conflict", ConflictID: "c1"}},
	})
	answer, err := newClient(t, srv.URL, secret).Ask(context.Background(), models.AskRequest{
		Question: "which date?", Context: models.AskContext{Attributes: map[string]string{"name": "Deepak"}},
	})
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if answer.Answer != "Keep the newer date." || answer.Provider != "groq" || len(answer.Proposals) != 1 {
		t.Errorf("answer = %+v", answer)
	}
	if (*got)["question"] != "which date?" {
		t.Errorf("question sent = %v", (*got)["question"])
	}
}

func TestNewClient_Validation(t *testing.T) {
	if _, err := NewClient("", secret); err == nil {
		t.Error("want an error without a base URL")
	}
	if _, err := NewClient("http://x", "short"); err == nil {
		t.Error("want an error for a short secret")
	}
}
