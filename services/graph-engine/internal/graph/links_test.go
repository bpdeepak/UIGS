package graph

import (
	"fmt"
	"testing"
	"time"

	"github.com/uigs/pkg/models"
)

func credential(id string, attributes map[string]string) LinkableCredential {
	return LinkableCredential{ID: id, Issuer: "did:web:issuer", IssuanceDate: "2024-01-01", Attributes: attributes}
}

func TestCandidates(t *testing.T) {
	creds := []LinkableCredential{
		credential("c1", map[string]string{"email": "a@example.com", "name": "B P Deepak"}),
		credential("c2", map[string]string{"email": "A@Example.com "}),
		credential("c3", map[string]string{"phone": "+91 94800 63513"}),
		credential("c4", map[string]string{"degree.name": "Computer Science"}),
	}

	got := Candidates(creds, nil, 0)

	if len(got) != 1 {
		t.Fatalf("candidates = %d, want 1: only c1 and c2 share a value", len(got))
	}
	if got[0].PairID != LinkPairID("c1", "c2") {
		t.Errorf("pair = %s, want the c1-c2 pair", got[0].PairID)
	}
	if got[0].Left.Attributes["email"] == "" || got[0].Right.Attributes["email"] == "" {
		t.Error("a candidate must carry both sides' attributes")
	}
}

func TestCandidates_RanksByWhatTheyShare(t *testing.T) {
	creds := []LinkableCredential{
		credential("c1", map[string]string{"email": "a@example.com", "name": "Deepak"}),
		credential("c2", map[string]string{"name": "Deepak"}),
		credential("c3", map[string]string{"email": "a@example.com", "name": "Deepak"}),
	}
	got := Candidates(creds, nil, 0)
	if len(got) != 3 {
		t.Fatalf("candidates = %d, want 3", len(got))
	}
	if got[0].Shared < got[len(got)-1].Shared {
		t.Errorf("pairs are not best first: %+v", got)
	}
}

func TestCandidates_SkipsDecidedAndUnrelatedPairs(t *testing.T) {
	creds := []LinkableCredential{
		credential("c1", map[string]string{"email": "a@example.com"}),
		credential("c2", map[string]string{"email": "a@example.com"}),
		credential("c3", map[string]string{"email": "other@example.com"}),
	}
	decided := map[string]bool{LinkPairID("c1", "c2"): true}
	if got := Candidates(creds, decided, 0); len(got) != 0 {
		t.Errorf("candidates = %+v, want none: the only shared pair was already answered", got)
	}
}

func TestCandidates_CapsToTheLimit(t *testing.T) {
	var creds []LinkableCredential
	for _, id := range []string{"c1", "c2", "c3", "c4"} {
		creds = append(creds, credential(id, map[string]string{"email": "same@example.com"}))
	}
	if got := Candidates(creds, nil, 3); len(got) != 3 {
		t.Errorf("candidates = %d, want the cap of 3", len(got))
	}
}

func TestCandidates_AreDeterministic(t *testing.T) {
	creds := []LinkableCredential{
		credential("c2", map[string]string{"email": "a@example.com"}),
		credential("c1", map[string]string{"email": "a@example.com"}),
	}
	first := Candidates(creds, nil, 0)
	second := Candidates([]LinkableCredential{creds[1], creds[0]}, nil, 0)
	if len(first) != 1 || len(second) != 1 || first[0].PairID != second[0].PairID || first[0].SourceID != second[0].SourceID {
		t.Errorf("order changed the result: %+v vs %+v", first, second)
	}
}

func TestLinkPairID_IsOrderIndependent(t *testing.T) {
	if LinkPairID("a", "b") != LinkPairID("b", "a") {
		t.Error("a pair must have one id whichever way round it is named")
	}
	if LinkPairID("a", "b") == LinkPairID("a", "c") {
		t.Error("different pairs must have different ids")
	}
}

func TestSuggestions(t *testing.T) {
	candidates := []LinkCandidate{
		{PairID: "p1", SourceID: "c1", TargetID: "c2"},
		{PairID: "p2", SourceID: "c1", TargetID: "c3"},
		{PairID: "p3", SourceID: "c2", TargetID: "c3"},
	}
	scores := []models.LinkScore{
		{PairID: "p1", Score: 0.7, AboveThreshold: true, Contributions: []models.LinkContribution{{Feature: "email_match", Weight: 1}}},
		{PairID: "p2", Score: 0.9, AboveThreshold: true},
		{PairID: "p3", Score: 0.2},
		{PairID: "unknown", Score: 1, AboveThreshold: true},
	}

	got := Suggestions(scores, candidates, 0)

	if len(got) != 2 {
		t.Fatalf("suggestions = %+v, want the two the scorer marked", got)
	}
	if got[0].PairID != "p2" || got[1].PairID != "p1" {
		t.Errorf("order = %s,%s, want best first", got[0].PairID, got[1].PairID)
	}
	if got[1].SourceID != "c1" || got[1].TargetID != "c2" {
		t.Errorf("suggestion lost its credential ids: %+v", got[1])
	}
	if len(got[1].Contributions) != 1 {
		t.Error("the explanation must survive")
	}
	if limited := Suggestions(scores, candidates, 1); len(limited) != 1 || limited[0].PairID != "p2" {
		t.Errorf("limit = %+v, want only the best pair", limited)
	}
}

func TestSuggestions_HonoursAPairTheScorerHeldBack(t *testing.T) {
	// A high score with thin evidence is held back by the scorer. Re-applying the
	// threshold here would put it back on the panel.
	candidates := []LinkCandidate{{PairID: "p1", SourceID: "c1", TargetID: "c2"}}
	scores := []models.LinkScore{{PairID: "p1", Score: 0.95, AboveThreshold: false}}
	if got := Suggestions(scores, candidates, 0); len(got) != 0 {
		t.Fatalf("suggestions = %+v, want none: the scorer held the pair back", got)
	}
}

func TestCandidates_BoundsThePairwiseLoop(t *testing.T) {
	// Every credential shares the same email, so without the cap this would be
	// 5000 credentials and 12.5 million pairs.
	var creds []LinkableCredential
	for i := 0; i < 5000; i++ {
		creds = append(creds, credential(fmt.Sprintf("c%04d", i), map[string]string{"email": "same@example.com"}))
	}
	start := time.Now()
	got := Candidates(creds, nil, 10)
	if len(got) != 10 {
		t.Errorf("candidates = %d, want the cap of 10", len(got))
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("took %v; the pairwise loop is not bounded", elapsed)
	}
	// The cap is on credentials, so at most C(64,2) pairs are ever considered.
	if max := MaxCandidateCredentials * (MaxCandidateCredentials - 1) / 2; len(Candidates(creds, nil, 0)) > max {
		t.Errorf("more than %d pairs were built", max)
	}
}
