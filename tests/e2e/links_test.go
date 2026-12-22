package e2e

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// The suggestion flow was the one part of phase 4 with no end-to-end coverage: the
// scorer, the LIKELY_SAME edges, the confirm/reject mutations and the audit events they
// write were each tested in their own service, but nothing proved the loop closes — that
// a suggestion the user answers is recorded, stops being suggested, and survives the
// rebuild the rest of the graph is designed around.
//
// These tests drive it over the real API against the Compose stack, with two accounts so
// one user's answers cannot mask the other's.

// linkSuggestion mirrors the GraphQL type, so a failure message can name the score.
type linkSuggestion struct {
	PairID        string  `json:"pairId"`
	SourceID      string  `json:"sourceId"`
	TargetID      string  `json:"targetId"`
	Score         float64 `json:"score"`
	Contributions []struct {
		Feature string  `json:"feature"`
		Value   float64 `json:"value"`
		Weight  float64 `json:"weight"`
	} `json:"contributions"`
}

// identityVC carries the attributes the scorer weighs most, so the pair is a suggestion
// the model should make rather than one the corroboration rule holds back.
//
// The issuer and the type differ between the two documents on purpose. The graph engine
// fingerprints a credential by its content, so two byte-identical uploads collapse into
// one node and there would be no pair to score; a job record and a degree for the same
// person differ in exactly these two fields, which is also why shared_issuer stays out of
// it and email, name and date of birth have to carry the match.
func identityVC(issuer, docType, email, name string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{
		"@context": ["https://www.w3.org/2018/credentials/v1"],
		"type": ["VerifiableCredential", %q],
		"issuer": %q,
		"issuanceDate": "2026-02-01T00:00:00Z",
		"credentialSubject": {
			"email": %q,
			"name": %q,
			"phone": "+919480063513",
			"dateOfBirth": "2004-12-26"
		}
	}`, docType, issuer, email, name))
}

// aPerson is the pair a real user has: an employment record and a degree that agree.
func aPerson(t *testing.T, u user, email, name string) {
	t.Helper()
	mustIngest(t, u, identityVC("did:example:e2e-employment", "EmploymentCredential", email, name))
	mustIngest(t, u, identityVC("did:example:e2e-university", "UniversityDegreeCredential", email, name))
	waitForCredentials(t, u, 2)
}

func suggestions(t *testing.T, u user) []linkSuggestion {
	t.Helper()
	var out struct {
		LinkSuggestions []linkSuggestion `json:"linkSuggestions"`
	}
	if errs := gql(t, u, `{ linkSuggestions(limit: 10) { pairId sourceId targetId score contributions { feature value weight } } }`, nil, &out); len(errs) > 0 {
		t.Fatalf("linkSuggestions: %v", errs)
	}
	return out.LinkSuggestions
}

func confirmLink(t *testing.T, u user, s linkSuggestion) []gqlError {
	t.Helper()
	var out struct {
		ConfirmLink bool `json:"confirmLink"`
	}
	return gql(t, u, `mutation($s: ID!, $t: ID!) { confirmLink(sourceId: $s, targetId: $t) }`,
		map[string]any{"s": s.SourceID, "t": s.TargetID}, &out)
}

func rejectLink(t *testing.T, u user, s linkSuggestion) []gqlError {
	t.Helper()
	var out struct {
		RejectLink bool `json:"rejectLink"`
	}
	return gql(t, u, `mutation($s: ID!, $t: ID!) { rejectLink(sourceId: $s, targetId: $t) }`,
		map[string]any{"s": s.SourceID, "t": s.TargetID}, &out)
}

// linkEdges returns the endpoints of every edge of one kind between two credentials.
func linkEdges(g identityGraph, kind string) map[string]bool {
	out := map[string]bool{}
	for _, e := range g.Edges {
		if e.EdgeType == kind {
			out[e.SourceID+"->"+e.TargetID] = true
			out[e.TargetID+"->"+e.SourceID] = true
		}
	}
	return out
}

func hasLinkEdge(g identityGraph, kind, a, b string) bool {
	return linkEdges(g, kind)[a+"->"+b]
}

// oneSuggestion waits for the pair to be suggested, which is asynchronous: the events go
// through the broker and the scorer is a separate service.
func oneSuggestion(t *testing.T, u user) linkSuggestion {
	t.Helper()
	var got []linkSuggestion
	waitFor(t, 60*time.Second, "the pair to be suggested", func() (bool, string) {
		got = suggestions(t, u)
		return len(got) == 1, fmt.Sprintf("%d suggestions, want exactly 1", len(got))
	})
	return got[0]
}

func TestLinkSuggestionConfirmedIsRecordedAndSurvivesARebuild(t *testing.T) {
	u := register(t)
	aPerson(t, u, "deepak.links@uigs.test", "Deepak B P")

	suggestion := oneSuggestion(t, u)
	if suggestion.Score <= 0 || suggestion.Score > 1 {
		t.Fatalf("score = %v, want a probability", suggestion.Score)
	}
	if len(suggestion.Contributions) == 0 {
		t.Fatal("a suggestion must explain itself: no contributions came back")
	}
	if suggestion.SourceID == suggestion.TargetID {
		t.Fatalf("a pair must be two credentials, got %q twice", suggestion.SourceID)
	}

	// The suggestion is also written to the graph, so the panel and the graph view agree.
	if g := fetchGraph(t, u); !hasLinkEdge(g, "LIKELY_SAME", suggestion.SourceID, suggestion.TargetID) {
		t.Fatalf("no LIKELY_SAME edge for the suggested pair in %d edges", len(g.Edges))
	}

	if errs := confirmLink(t, u, suggestion); len(errs) > 0 {
		t.Fatalf("confirmLink: %v", errs)
	}

	waitFor(t, 30*time.Second, "the confirmed edge", func() (bool, string) {
		if hasLinkEdge(fetchGraph(t, u), "CONFIRMED_SAME", suggestion.SourceID, suggestion.TargetID) {
			return true, ""
		}
		return false, "no CONFIRMED_SAME edge yet"
	})

	// The pair is answered, so it is not offered again.
	if got := suggestions(t, u); len(got) != 0 {
		t.Fatalf("a confirmed pair is still suggested: %+v", got)
	}

	// A second answer is refused rather than silently overwriting the first.
	if errs := confirmLink(t, u, suggestion); len(errs) == 0 || errs[0].Code() != "ALREADY_DECIDED" {
		t.Fatalf("second confirmLink errors = %v, want ALREADY_DECIDED", errs)
	}

	// Neo4j is a projection: wiping it and replaying the audit log must bring the answer
	// back, or a rebuild would silently forget what the user said.
	cypher(t, fmt.Sprintf(`MATCH (u:User {node_id: '%s'})
		OPTIONAL MATCH (u)<-[:BELONGS_TO]-(c)
		OPTIONAL MATCH (c)-[:SUPPORTS]->(cl)
		DETACH DELETE u, c, cl`, u.ID))
	docker(t, "exec", "uigs-redis", "redis-cli", "INCR", "graphver:"+u.ID)
	docker(t, "exec", "uigs-ingestion", "./main", "replay", "--user", u.ID)

	waitFor(t, 60*time.Second, "the decision to survive the rebuild", func() (bool, string) {
		g := fetchGraph(t, u)
		if g.count("Credential") != 2 {
			return false, fmt.Sprintf("%d credentials after the replay, want 2", g.count("Credential"))
		}
		if hasLinkEdge(g, "CONFIRMED_SAME", suggestion.SourceID, suggestion.TargetID) {
			return true, ""
		}
		return false, "the rebuilt graph lost the confirmed link"
	})

	// And it is still not suggested after the rebuild.
	if got := suggestions(t, u); len(got) != 0 {
		t.Fatalf("the rebuilt graph suggests an answered pair again: %+v", got)
	}
}

func TestLinkSuggestionRejectedIsKeptOutOfTheList(t *testing.T) {
	u := register(t)
	aPerson(t, u, "reject.links@uigs.test", "Meera Iyer")

	suggestion := oneSuggestion(t, u)

	if errs := rejectLink(t, u, suggestion); len(errs) > 0 {
		t.Fatalf("rejectLink: %v", errs)
	}

	waitFor(t, 30*time.Second, "the rejection edge", func() (bool, string) {
		if hasLinkEdge(fetchGraph(t, u), "LINK_REJECTED", suggestion.SourceID, suggestion.TargetID) {
			return true, ""
		}
		return false, "no LINK_REJECTED edge yet"
	})

	if got := suggestions(t, u); len(got) != 0 {
		t.Fatalf("a rejected pair is suggested again: %+v", got)
	}

	// Rejecting is an answer too: it cannot be turned into a confirmation afterwards.
	if errs := confirmLink(t, u, suggestion); len(errs) == 0 || errs[0].Code() != "ALREADY_DECIDED" {
		t.Fatalf("confirm after reject errors = %v, want ALREADY_DECIDED", errs)
	}
}

func TestLinkSuggestionsAreScopedToTheCaller(t *testing.T) {
	alice := register(t)
	bob := register(t)
	aPerson(t, alice, "scoped.links@uigs.test", "Arjun Rao")

	suggestion := oneSuggestion(t, alice)

	// Bob has no credentials, so he has nothing to be suggested.
	if got := suggestions(t, bob); len(got) != 0 {
		t.Fatalf("another user's suggestions leaked: %+v", got)
	}

	// Answering a pair he does not own is refused without telling him it exists: the
	// resolver reports "not found" as false, not as an error naming the pair.
	var out struct {
		ConfirmLink bool `json:"confirmLink"`
	}
	if errs := gql(t, bob, `mutation($s: ID!, $t: ID!) { confirmLink(sourceId: $s, targetId: $t) }`,
		map[string]any{"s": suggestion.SourceID, "t": suggestion.TargetID}, &out); len(errs) > 0 {
		t.Fatalf("confirmLink on someone else's pair errored instead of answering false: %v", errs)
	}
	if out.ConfirmLink {
		t.Fatal("confirmLink on someone else's pair returned true")
	}

	// Alice's pair is untouched: still unanswered, still suggested.
	if got := suggestions(t, alice); len(got) != 1 {
		t.Fatalf("alice's pair changed after bob's attempt: %d suggestions, want 1", len(got))
	}
	if hasLinkEdge(fetchGraph(t, alice), "CONFIRMED_SAME", suggestion.SourceID, suggestion.TargetID) {
		t.Fatal("bob's attempt confirmed alice's pair")
	}
}
