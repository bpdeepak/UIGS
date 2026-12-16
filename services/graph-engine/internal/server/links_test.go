package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/uigs/graph-engine/internal/assistant"
	"github.com/uigs/graph-engine/internal/gql"
	"github.com/uigs/graph-engine/internal/graph"
	"github.com/uigs/graph-engine/internal/intelclient"
	"github.com/uigs/pkg/models"
)

// Queries as the dashboard sends them.
const (
	linkSuggestionsQuery = `
  query LinkSuggestions($limit: Int) {
    linkSuggestions(limit: $limit) { pairId sourceId targetId score contributions { feature value weight } }
  }`
	confirmLinkMutation = `mutation ConfirmLink($sourceId: ID!, $targetId: ID!) { confirmLink(sourceId: $sourceId, targetId: $targetId) }`
	rejectLinkMutation  = `mutation RejectLink($sourceId: ID!, $targetId: ID!) { rejectLink(sourceId: $sourceId, targetId: $targetId) }`
	askAssistantQuery   = `mutation Ask($question: String!) { askAssistant(question: $question) { answer provider proposals { kind conflictId preferredClaimId note } } }`
)

type fakeLinks struct {
	suggestions []graph.LinkSuggestion
	suggestErr  error
	decideErr   error
	confirmed   bool
	gotLimit    int
	gotPair     [2]string
}

func (f *fakeLinks) Suggest(_ context.Context, _ string, limit int) ([]graph.LinkSuggestion, error) {
	f.gotLimit = limit
	return f.suggestions, f.suggestErr
}

func (f *fakeLinks) Confirm(_ context.Context, _, sourceID, targetID string) (bool, error) {
	f.confirmed, f.gotPair = true, [2]string{sourceID, targetID}
	return f.decideErr == nil, f.decideErr
}

func (f *fakeLinks) Reject(_ context.Context, _, sourceID, targetID string) (bool, error) {
	f.confirmed, f.gotPair = false, [2]string{sourceID, targetID}
	return f.decideErr == nil, f.decideErr
}

type fakeAssistant struct {
	answer    models.AskResponse
	err       error
	got       string
	gotReveal bool
}

func (f *fakeAssistant) Ask(_ context.Context, _, question string, revealPrivate bool) (models.AskResponse, error) {
	f.got, f.gotReveal = question, revealPrivate
	return f.answer, f.err
}

func newLinkServer(t *testing.T, links *fakeLinks, ask *fakeAssistant) testServer {
	t.Helper()
	res := &gql.Resolver{Store: &fakeStore{}, Queue: &fakeQueue{connected: true}, Cache: &fakeCache{}}
	if links != nil {
		res.Links = links
	}
	if ask != nil {
		res.Assistant = ask
	}
	return newTestServerWith(t, res, false)
}

func TestLinkSuggestions_ReturnsScoresAndExplanations(t *testing.T) {
	links := &fakeLinks{suggestions: []graph.LinkSuggestion{{
		PairID: "p1", SourceID: "c1", TargetID: "c2", Score: 0.88,
		Contributions: []models.LinkContribution{{Feature: "email_match", Value: 1, Weight: 0.7}},
	}}}
	srv := newLinkServer(t, links, nil)

	data := postGraphQL(t, srv.URL, linkSuggestionsQuery, map[string]any{"limit": 5})
	got := data["linkSuggestions"].([]any)
	if len(got) != 1 {
		t.Fatalf("suggestions = %v", got)
	}
	first := got[0].(map[string]any)
	if first["pairId"] != "p1" || first["score"] != 0.88 || first["sourceId"] != "c1" {
		t.Errorf("suggestion = %v", first)
	}
	contributions := first["contributions"].([]any)
	if len(contributions) != 1 || contributions[0].(map[string]any)["feature"] != "email_match" {
		t.Errorf("explanation = %v", contributions)
	}
	if links.gotLimit != 5 {
		t.Errorf("limit passed = %d, want 5", links.gotLimit)
	}
}

func TestLinkSuggestions_RefusesAnOutOfRangeLimit(t *testing.T) {
	srv := newLinkServer(t, &fakeLinks{}, nil)
	_, out := doGraphQL(t, srv.URL, "", linkSuggestionsQuery, map[string]any{"limit": 0})
	if code := errorCode(t, out); code != "BAD_USER_INPUT" {
		t.Errorf("code = %s, want BAD_USER_INPUT", code)
	}
}

func TestLinkSuggestions_EmptyWithoutAScorer(t *testing.T) {
	srv := newLinkServer(t, nil, nil)
	data := postGraphQL(t, srv.URL, linkSuggestionsQuery, nil)
	if got := data["linkSuggestions"].([]any); len(got) != 0 {
		t.Errorf("suggestions = %v, want an empty list", got)
	}
}

func TestConfirmAndRejectLink(t *testing.T) {
	links := &fakeLinks{}
	srv := newLinkServer(t, links, nil)

	data := postGraphQL(t, srv.URL, confirmLinkMutation, map[string]any{"sourceId": "c1", "targetId": "c2"})
	if data["confirmLink"] != true || !links.confirmed || links.gotPair != [2]string{"c1", "c2"} {
		t.Errorf("confirm = %v, recorded %v %v", data["confirmLink"], links.confirmed, links.gotPair)
	}
	data = postGraphQL(t, srv.URL, rejectLinkMutation, map[string]any{"sourceId": "c1", "targetId": "c2"})
	if data["rejectLink"] != true || links.confirmed {
		t.Errorf("reject = %v, confirmed=%v", data["rejectLink"], links.confirmed)
	}
}

func TestLinkMutations_MapTheOutcomes(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode string
	}{
		{"pair not in the graph", graph.ErrLinkNotFound, ""},
		{"already answered", graph.ErrLinkAlreadyDecided, "ALREADY_DECIDED"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := newLinkServer(t, &fakeLinks{decideErr: tc.err}, nil)
			_, out := doGraphQL(t, srv.URL, "", confirmLinkMutation, map[string]any{"sourceId": "c1", "targetId": "c2"})
			if tc.wantCode == "" {
				data, ok := out["data"].(map[string]any)
				if !ok || data["confirmLink"] != false {
					t.Fatalf("want false for a pair that is not there, got %v", out)
				}
				return
			}
			if code := errorCode(t, out); code != tc.wantCode {
				t.Errorf("code = %s, want %s", code, tc.wantCode)
			}
		})
	}
}

func TestAskAssistant(t *testing.T) {
	ask := &fakeAssistant{answer: models.AskResponse{
		Answer: "Keep the newer date.", Provider: "groq",
		Proposals: []models.LinkProposal{{Kind: "resolve_conflict", ConflictID: "c1", PreferredClaimID: "a", Note: "newer"}},
	}}
	srv := newLinkServer(t, nil, ask)

	data := postGraphQL(t, srv.URL, askAssistantQuery, map[string]any{"question": "which date of birth?"})
	got := data["askAssistant"].(map[string]any)
	if got["answer"] != "Keep the newer date." || got["provider"] != "groq" {
		t.Errorf("answer = %v", got)
	}
	proposals := got["proposals"].([]any)
	if len(proposals) != 1 || proposals[0].(map[string]any)["kind"] != "resolve_conflict" {
		t.Errorf("proposals = %v", proposals)
	}
	if ask.got != "which date of birth?" {
		t.Errorf("question = %q", ask.got)
	}
}

func TestAskAssistant_MapsTheStates(t *testing.T) {
	tests := []struct {
		name     string
		ask      *fakeAssistant
		wantCode string
	}{
		{"no model configured", nil, "ASSISTANT_DISABLED"},
		{"quota spent", &fakeAssistant{err: assistant.ErrQuota}, "ASSISTANT_QUOTA"},
		{"rate limited", &fakeAssistant{err: intelclient.ErrAssistantBusy}, "ASSISTANT_BUSY"},
		{"provider refused", &fakeAssistant{err: intelclient.ErrAssistantUnavailable}, "ASSISTANT_UNAVAILABLE"},
		{"unreadable answer", &fakeAssistant{err: intelclient.ErrAssistantUnusable}, "ASSISTANT_UNPARSEABLE"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := newLinkServer(t, nil, tc.ask)
			_, out := doGraphQL(t, srv.URL, "", askAssistantQuery, map[string]any{"question": "hi?"})
			if code := errorCode(t, out); code != tc.wantCode {
				t.Errorf("code = %s, want %s", code, tc.wantCode)
			}
		})
	}
}

func TestAskAssistant_CarriesThePrivacySwitch(t *testing.T) {
	// The dashboard's "show private details" switch travels as a header, so an
	// answer can respect it. Anything but an explicit true must read as hidden:
	// a missing or malformed header may never reveal a private value.
	for _, tc := range []struct {
		header string
		want   bool
	}{
		{"", false},
		{"false", false},
		{"no", false},
		{"true", true},
		{"TRUE", true},
	} {
		ask := &fakeAssistant{answer: models.AskResponse{Answer: "ok", Provider: "groq"}}
		srv := newLinkServer(t, nil, ask)
		body, err := json.Marshal(map[string]any{
			"query":     askAssistantQuery,
			"variables": map[string]any{"question": "when was I born?"},
		})
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/graphql", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if tc.header != "" {
			req.Header.Set("X-Reveal-Private", tc.header)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if ask.gotReveal != tc.want {
			t.Errorf("header %q: reveal = %v, want %v", tc.header, ask.gotReveal, tc.want)
		}
	}
}

func TestAskAssistant_RejectsAnEmptyQuestion(t *testing.T) {
	srv := newLinkServer(t, nil, &fakeAssistant{})
	_, out := doGraphQL(t, srv.URL, "", askAssistantQuery, map[string]any{"question": "   "})
	if code := errorCode(t, out); code != "BAD_USER_INPUT" {
		t.Errorf("code = %s, want BAD_USER_INPUT", code)
	}
}
