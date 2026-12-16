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
	gotLink    models.LinkDecision
	links      []models.LinkDecision
	linkErr    error
	replaceErr error
	replaced   []Decomposition
}

func (f *fakeApplier) ReplaceUserGraph(_ context.Context, userID string, ds []Decomposition) ([]ApplyResult, error) {
	if f.replaceErr != nil {
		return nil, f.replaceErr
	}
	f.gotUser, f.replaced = userID, ds
	out := make([]ApplyResult, len(ds))
	for i, d := range ds {
		out[i] = ApplyResult{CredentialID: "cred-" + d.Credential.EventID}
	}
	return out, nil
}

func (f *fakeApplier) Apply(context.Context, Decomposition) (ApplyResult, error) {
	return f.result, nil
}

func (f *fakeApplier) ApplyDecision(_ context.Context, userID string, d models.Decision) (bool, error) {
	f.gotUser, f.gotDecided = userID, d
	return f.changed, f.decideErr
}

func (f *fakeApplier) ApplyLinkDecision(_ context.Context, userID string, d models.LinkDecision) (bool, error) {
	f.gotUser, f.gotLink = userID, d
	f.links = append(f.links, d)
	return f.changed, f.linkErr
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

func resetMessage(creds ...any) models.QueueMessage {
	return models.QueueMessage{EventID: "r1", UserID: "u1", SourceType: models.SourceTypeReset,
		Payload: map[string]any{"credentials": creds}}
}

func resetCredential(eventID, expiration string) map[string]any {
	return map[string]any{"event_id": eventID, "payload": vcMessage(expiration).Payload}
}

func TestProcessor_Reset(t *testing.T) {
	t.Run("replaces the graph with every credential, keeping their event ids", func(t *testing.T) {
		store := &fakeApplier{}
		changed := 0
		var scheduled []string
		p := NewProcessor(store, Hooks{
			GraphChanged: func(context.Context, string) { changed++ },
			CredentialStored: func(_ context.Context, _, credID, _ string) {
				scheduled = append(scheduled, credID)
			},
		}, quiet)

		msg := resetMessage(resetCredential("e1", ""), resetCredential("e2", "2999-01-01T00:00:00Z"))
		if err := p.Handle(context.Background(), msg); err != nil {
			t.Fatal(err)
		}
		if store.gotUser != "u1" || len(store.replaced) != 2 ||
			store.replaced[0].Credential.EventID != "e1" || store.replaced[1].Credential.EventID != "e2" {
			t.Fatalf("store got user %q, %d credentials", store.gotUser, len(store.replaced))
		}
		if changed != 1 {
			t.Errorf("graph changed hook ran %d times, want 1", changed)
		}
		if len(scheduled) != 1 || scheduled[0] != "cred-e2" {
			t.Errorf("expiry scheduled for %v, want only cred-e2", scheduled)
		}
	})

	t.Run("a reset clears the day's question budget with the graph", func(t *testing.T) {
		// The nightly demo reset rebuilds the demo graph. Its shared question budget
		// has to start again with it, or the first visitor of the day is told the
		// budget is spent on a question nobody asked.
		var reset []string
		p := NewProcessor(&fakeApplier{}, Hooks{
			GraphReset: func(_ context.Context, userID string) { reset = append(reset, userID) },
		}, quiet)
		if err := p.Handle(context.Background(), resetMessage(resetCredential("e1", ""))); err != nil {
			t.Fatal(err)
		}
		if len(reset) != 1 || reset[0] != "u1" {
			t.Errorf("budget reset for %v, want [u1]", reset)
		}
	})

	t.Run("an empty reset clears the graph", func(t *testing.T) {
		store := &fakeApplier{}
		if err := NewProcessor(store, Hooks{}, quiet).Handle(context.Background(), resetMessage()); err != nil {
			t.Fatal(err)
		}
		if store.gotUser != "u1" || len(store.replaced) != 0 {
			t.Errorf("store got user %q, %d credentials", store.gotUser, len(store.replaced))
		}
	})

	invalid := []struct {
		name string
		msg  models.QueueMessage
	}{
		{"credential without event id", resetMessage(map[string]any{"payload": vcMessage("").Payload})},
		{"credential that is not a VC", resetMessage(map[string]any{"event_id": "e1", "payload": map[string]any{"x": 1}})},
		{"payload that is not a reset", models.QueueMessage{EventID: "r1", UserID: "u1", SourceType: models.SourceTypeReset,
			Payload: map[string]any{"credentials": "nope"}}},
	}
	for _, tc := range invalid {
		t.Run(tc.name+" is permanent", func(t *testing.T) {
			store := &fakeApplier{}
			err := NewProcessor(store, Hooks{}, quiet).Handle(context.Background(), tc.msg)
			if !errors.Is(err, ErrInvalidEvent) {
				t.Fatalf("Handle error = %v, want ErrInvalidEvent", err)
			}
			if store.gotUser != "" {
				t.Error("store was called for an invalid reset")
			}
		})
	}

	t.Run("replays the answers the user already gave", func(t *testing.T) {
		store := &fakeApplier{changed: true}
		msg := resetMessage(resetCredential("e1", ""))
		msg.Payload["links"] = []any{
			map[string]any{"source_id": "cred-a", "target_id": "cred-b", "confirmed": true},
			map[string]any{"source_id": "cred-a", "target_id": "cred-c", "confirmed": false},
		}
		if err := NewProcessor(store, Hooks{}, quiet).Handle(context.Background(), msg); err != nil {
			t.Fatal(err)
		}
		if len(store.links) != 2 {
			t.Fatalf("replayed %d answers, want 2", len(store.links))
		}
		if !store.links[0].Confirmed || store.links[1].Confirmed {
			t.Errorf("replayed %+v, want the answers as they were given", store.links)
		}
	})

	t.Run("a reset link that names no pair is permanent", func(t *testing.T) {
		msg := resetMessage(resetCredential("e1", ""))
		msg.Payload["links"] = []any{map[string]any{"source_id": "cred-a", "confirmed": true}}
		store := &fakeApplier{}
		if err := NewProcessor(store, Hooks{}, quiet).Handle(context.Background(), msg); !errors.Is(err, ErrInvalidEvent) {
			t.Fatalf("Handle error = %v, want ErrInvalidEvent", err)
		}
		if len(store.replaced) != 0 {
			t.Error("the graph was replaced for an invalid reset")
		}
	})

	t.Run("store failure is retried", func(t *testing.T) {
		storeDown := errors.New("neo4j down")
		err := NewProcessor(&fakeApplier{replaceErr: storeDown}, Hooks{}, quiet).
			Handle(context.Background(), resetMessage(resetCredential("e1", "")))
		if !errors.Is(err, storeDown) {
			t.Fatalf("Handle error = %v, want %v", err, storeDown)
		}
	})
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func linkMessage(payload map[string]any) models.QueueMessage {
	return models.QueueMessage{EventID: "l1", UserID: "u1", SourceType: models.SourceTypeLink, Payload: payload}
}

func TestProcessor_LinkDecisions(t *testing.T) {
	tests := []struct {
		name     string
		payload  map[string]any
		changed  bool
		wantErr  bool
		wantSent bool
	}{
		{"confirmed", map[string]any{"source_id": "c1", "target_id": "c2", "confirmed": true}, true, false, true},
		{"rejected", map[string]any{"source_id": "c1", "target_id": "c2", "confirmed": false}, false, false, true},
		{"same credential twice", map[string]any{"source_id": "c1", "target_id": "c1", "confirmed": true}, true, true, false},
		{"missing target", map[string]any{"source_id": "c1", "confirmed": true}, true, true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var changed bool
			applier := &fakeApplier{changed: tc.changed}
			p := NewProcessor(applier, Hooks{
				GraphChanged: func(context.Context, string) { changed = true },
			}, slog.New(slog.NewTextHandler(io.Discard, nil)))

			err := p.Handle(context.Background(), linkMessage(tc.payload))
			if gotErr := err != nil; gotErr != tc.wantErr {
				t.Fatalf("error = %v, want an error: %v", err, tc.wantErr)
			}
			if !tc.wantSent {
				if applier.gotUser != "" {
					t.Errorf("decision reached the store: %+v", applier.gotLink)
				}
				return
			}
			if applier.gotUser != "u1" || applier.gotLink.SourceID != "c1" || applier.gotLink.TargetID != "c2" {
				t.Errorf("store got %+v for %q", applier.gotLink, applier.gotUser)
			}
			if changed != tc.changed {
				t.Errorf("graph change hook = %v, want %v", changed, tc.changed)
			}
		})
	}
}
