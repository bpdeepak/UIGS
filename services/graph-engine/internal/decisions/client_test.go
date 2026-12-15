package decisions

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

var decision = models.Decision{ConflictID: "c1", ClaimAID: "a", ClaimBID: "b", PreferredClaimID: "b"}

// ingestionStub verifies the signature like ingestion does and answers with status.
// Both internal decision endpoints are served, as ingestion serves them.
func ingestionStub(t *testing.T, status int) (*httptest.Server, *map[string]any) {
	t.Helper()
	key, err := auth.NewServiceKey(secret)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/internal/v1/decisions" && r.URL.Path != "/internal/v1/link-decisions" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if key.Verify(r, body, time.Now()) != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if err := json.Unmarshal(body, &got); err != nil {
			t.Errorf("decoding body: %v", err)
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

func newClient(t *testing.T, baseURL, secretKey string) *Client {
	t.Helper()
	c, err := NewClient(baseURL, secretKey)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRecord(t *testing.T) {
	srv, got := ingestionStub(t, http.StatusCreated)
	if err := newClient(t, srv.URL, secret).Record(context.Background(), "u1", decision); err != nil {
		t.Fatalf("Record: %v", err)
	}
	want := map[string]any{"user_id": "u1", "conflict_id": "c1", "claim_a_id": "a", "claim_b_id": "b", "preferred_claim_id": "b"}
	for k, v := range want {
		if (*got)[k] != v {
			t.Errorf("body[%s] = %v, want %v", k, (*got)[k], v)
		}
	}
}

func TestRecord_Failures(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		secret  string
		wantErr error
	}{
		{"already decided", http.StatusConflict, secret, ErrAlreadyDecided},
		{"server error", http.StatusInternalServerError, secret, errUnexpectedStatus},
		{"wrong secret", http.StatusCreated, "another-secret-that-is-32-bytes-long!!", errUnexpectedStatus},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := ingestionStub(t, tc.status)
			err := newClient(t, srv.URL, tc.secret).Record(context.Background(), "u1", decision)
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("Record error = %v, want %v", err, tc.wantErr)
			}
		})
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

func TestRecordLink(t *testing.T) {
	srv, got := ingestionStub(t, http.StatusCreated)
	decision := models.LinkDecision{SourceID: "c1", TargetID: "c2", Confirmed: true}
	if err := newClient(t, srv.URL, secret).RecordLink(context.Background(), "u1", decision); err != nil {
		t.Fatalf("RecordLink: %v", err)
	}
	want := map[string]any{"user_id": "u1", "source_id": "c1", "target_id": "c2", "confirmed": true}
	for k, v := range want {
		if (*got)[k] != v {
			t.Errorf("body[%s] = %v, want %v", k, (*got)[k], v)
		}
	}
}

func TestRecordLink_AlreadyAnswered(t *testing.T) {
	srv, _ := ingestionStub(t, http.StatusConflict)
	err := newClient(t, srv.URL, secret).RecordLink(context.Background(), "u1", models.LinkDecision{SourceID: "c1", TargetID: "c2"})
	if !errors.Is(err, ErrAlreadyDecided) {
		t.Errorf("error = %v, want ErrAlreadyDecided", err)
	}
}
