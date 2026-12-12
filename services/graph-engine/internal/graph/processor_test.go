package graph

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/uigs/pkg/models"
)

type fakeApplier struct {
	result     ApplyResult
	changed    bool
	decideErr  error
	gotUser    string
	gotDecided models.Decision
}

func (f *fakeApplier) Apply(context.Context, Decomposition) (ApplyResult, error) {
	return f.result, nil
}

func (f *fakeApplier) ApplyDecision(_ context.Context, userID string, d models.Decision) (bool, error) {
	f.gotUser, f.gotDecided = userID, d
	return f.changed, f.decideErr
}

func vcMessage(expiration string) models.QueueMessage {
	payload := map[string]any{
		"type":              []any{"VerifiableCredential"},
		"issuer":            "did:example:issuer",
		"issuanceDate":      "2024-01-01T00:00:00Z",
		"credentialSubject": map[string]any{"name": "Ada"},
	}
	if expiration != "" {
		payload["expirationDate"] = expiration
	}
	return models.QueueMessage{EventID: "e1", UserID: "u1", SourceType: models.SourceTypeVC, Payload: payload}
}

func TestProcessor_Hooks(t *testing.T) {
	tests := []struct {
		name          string
		result        ApplyResult
		expiration    string
		wantChanged   bool
		wantScheduled bool
	}{
		{"new credential with expiry", ApplyResult{CredentialID: "c1"}, "2030-01-01", true, true},
		{"new credential without expiry", ApplyResult{CredentialID: "c1"}, "", true, false},
		{"redelivery reschedules but does not invalidate", ApplyResult{Duplicate: true, CredentialID: "c1"}, "2030-01-01", false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var changed, scheduled bool
			p := NewProcessor(&fakeApplier{result: tc.result}, Hooks{
				GraphChanged: func(_ context.Context, userID string) { changed = userID == "u1" },
				CredentialStored: func(_ context.Context, userID, credID, exp string) {
					scheduled = userID == "u1" && credID == "c1" && exp == tc.expiration
				},
			}, slog.New(slog.NewTextHandler(io.Discard, nil)))

			if err := p.Handle(context.Background(), vcMessage(tc.expiration)); err != nil {
				t.Fatal(err)
			}
			if changed != tc.wantChanged || scheduled != tc.wantScheduled {
				t.Errorf("changed=%v scheduled=%v, want %v/%v", changed, scheduled, tc.wantChanged, tc.wantScheduled)
			}
		})
	}
}

func decisionMessage(payload map[string]any) models.QueueMessage {
	return models.QueueMessage{EventID: "d1", UserID: "u1", SourceType: models.SourceTypeDecision, Payload: payload}
}

func validDecision() map[string]any {
	return map[string]any{"conflict_id": "c1", "claim_a_id": "a", "claim_b_id": "b", "preferred_claim_id": "b"}
}

func TestProcessor_Decisions(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	storeDown := errors.New("neo4j down")
	tests := []struct {
		name        string
		payload     map[string]any
		changed     bool
		storeErr    error
		wantErr     error
		wantChanged bool
	}{
		{"applies and invalidates", validDecision(), true, nil, nil, true},
		{"already applied changes nothing", validDecision(), false, nil, nil, false},
		{"store failure is retried", validDecision(), false, storeDown, storeDown, false},
		{"missing conflict id is permanent", map[string]any{"preferred_claim_id": "b", "claim_a_id": "a", "claim_b_id": "b"}, false, nil, ErrInvalidEvent, false},
		{"preferred claim outside the pair is permanent", map[string]any{"conflict_id": "c1", "claim_a_id": "a", "claim_b_id": "b", "preferred_claim_id": "z"}, false, nil, ErrInvalidEvent, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeApplier{changed: tc.changed, decideErr: tc.storeErr}
			changed := false
			p := NewProcessor(store, Hooks{GraphChanged: func(context.Context, string) { changed = true }}, quiet)

			err := p.Handle(context.Background(), decisionMessage(tc.payload))
			if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
				t.Fatalf("Handle error = %v, want %v", err, tc.wantErr)
			}
			if changed != tc.wantChanged {
				t.Errorf("graph changed hook = %v, want %v", changed, tc.wantChanged)
			}
			if tc.wantErr == nil && (store.gotUser != "u1" || store.gotDecided.ConflictID != "c1" || store.gotDecided.PreferredClaimID != "b") {
				t.Errorf("store got %q %+v", store.gotUser, store.gotDecided)
			}
		})
	}
}
