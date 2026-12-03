package graph

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/uigs/pkg/models"
)

type fakeApplier struct{ result ApplyResult }

func (f fakeApplier) Apply(context.Context, Decomposition) (ApplyResult, error) { return f.result, nil }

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
			p := NewProcessor(fakeApplier{tc.result}, Hooks{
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
