package intelclient

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestAsk_AProviderRefusalIsNotDisabled(t *testing.T) {
	// Same status as a missing key, different meaning: the model name or key is
	// wrong, so the dashboard must not tell the visitor to try again later.
	srv, _, _ := intelligenceStub(t, http.StatusServiceUnavailable, map[string]string{
		"detail": "assistant_provider_error", "message": "the model refused the request",
	})
	_, err := newClient(t, srv.URL, secret).Ask(context.Background(), models.AskRequest{Question: "why?"})
	if !errors.Is(err, ErrAssistantUnavailable) {
		t.Fatalf("error = %v, want %v", err, ErrAssistantUnavailable)
	}
	if errors.Is(err, ErrAssistantDisabled) {
		t.Errorf("a refusal must not read as a missing key")
	}
}

func TestAsk_AnUnreadableAnswerIsNotAProviderFault(t *testing.T) {
	srv, _, _ := intelligenceStub(t, http.StatusServiceUnavailable, map[string]string{
		"detail": "assistant_unparseable", "message": "the assistant could not produce a usable answer",
	})
	_, err := newClient(t, srv.URL, secret).Ask(context.Background(), models.AskRequest{Question: "why?"})
	if !errors.Is(err, ErrAssistantUnusable) {
		t.Fatalf("error = %v, want %v", err, ErrAssistantUnusable)
	}
	if errors.Is(err, ErrAssistantUnavailable) || errors.Is(err, ErrAssistantDisabled) {
		t.Errorf("an unreadable answer must not read as a key problem")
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

func TestScore_RefusesAnOversizedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		// More than the client will buffer.
		_, _ = w.Write([]byte(`{"model":"` + strings.Repeat("x", maxResponseBody) + `"}`))
	}))
	t.Cleanup(srv.Close)

	_, err := newClient(t, srv.URL, secret).Score(context.Background(), nil, 0.6)
	if !errors.Is(err, errUnexpectedStatus) {
		t.Fatalf("error = %v, want the response to be refused", err)
	}
	if !strings.Contains(err.Error(), "larger than") {
		t.Errorf("error = %v, want it to say the response was too large", err)
	}
}

func TestScore_GivesUpWhenTheCallerCancels(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release // hold the request until the test lets go
	}))
	t.Cleanup(func() { close(release); srv.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := newClient(t, srv.URL, secret).Score(ctx, nil, 0.6)
	if err == nil {
		t.Fatal("want an error when the context expires")
	}
	if !errors.Is(err, context.DeadlineExceeded) && !strings.Contains(err.Error(), "deadline") {
		t.Errorf("error = %v, want the deadline to be reported", err)
	}
	// The client timeout is 30 s; the context must be what ends the call.
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("call took %v, want it to stop with the context", elapsed)
	}
}


func TestAssistantIdentity_ComesFromHealth(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/health" {
			t.Errorf("path = %s, want /health", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status": "healthy", "assistant": "groq",
			"assistant_model": "openai/gpt-oss-20b", "assistant_prompt_version": "2026-12-15.3",
		})
	}))
	defer srv.Close()

	client := newClient(t, srv.URL, secret)
	model, prompt := client.AssistantIdentity(context.Background())
	if model != "openai/gpt-oss-20b" || prompt != "2026-12-15.3" {
		t.Fatalf("identity = %q/%q", model, prompt)
	}
	// Held for a minute, so asking again does not cost a request per question.
	if _, _ = client.AssistantIdentity(context.Background()); calls != 1 {
		t.Errorf("health calls = %d, want 1", calls)
	}
}

func TestAssistantIdentity_IsEmptyWhenTheServiceIsUnreachable(t *testing.T) {
	client, err := NewClient("http://127.0.0.1:1", secret)
	if err != nil {
		t.Fatal(err)
	}
	model, prompt := client.AssistantIdentity(context.Background())
	if model != "" || prompt != "" {
		t.Errorf("identity = %q/%q, want empty", model, prompt)
	}
}
