// Package e2e drives the running Compose stack end to end. Run it with `make test-e2e`.
package e2e

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

var samples = []string{
	"vc-conflicting-dob.json", // expired since 2025-02-01
	"vc-employment.json",
	"vc-government-id.json",
	"vc-university-degree.json",
}

func TestMain(m *testing.M) {
	if os.Getenv("UIGS_E2E") == "" && os.Getenv("UIGS_SMOKE") == "" {
		fmt.Println("skipping: set UIGS_E2E=1 (make test-e2e) or UIGS_SMOKE=1 (make smoke) with a stack running")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// TestPipeline runs one user's story in order; later steps build on earlier ones.
func TestPipeline(t *testing.T) {
	if os.Getenv("UIGS_E2E") == "" {
		t.Skip("needs the local Compose stack: UIGS_E2E=1")
	}
	for _, url := range []string{ingestURL + "/ready", graphURL + "/ready"} {
		if status := doJSON(t, http.MethodGet, url, "", nil, nil, nil); status != http.StatusOK {
			t.Fatalf("%s: status %d; is the stack up (make up)?", url, status)
		}
	}
	alice, bob := register(t), register(t)

	t.Run("ingest is idempotent", func(t *testing.T) {
		ids := map[string]string{}
		for _, name := range samples {
			status, res := ingest(t, alice, readSample(t, name), "e2e-"+name)
			if status != http.StatusCreated {
				t.Fatalf("ingest %s: status %d", name, status)
			}
			ids[name] = res.EventID
		}
		status, res := ingest(t, alice, readSample(t, samples[0]), "e2e-"+samples[0])
		if status != http.StatusOK || res.EventID != ids[samples[0]] || res.Status != "duplicate" {
			t.Fatalf("repeat with same Idempotency-Key: status %d, %+v; want 200 duplicate %s", status, res, ids[samples[0]])
		}
		var events struct {
			Count int `json:"count"`
		}
		doJSON(t, http.MethodGet, ingestURL+"/api/v1/events", alice.Token, nil, nil, &events)
		if events.Count != len(samples) {
			t.Fatalf("audit log has %d events, want %d", events.Count, len(samples))
		}
	})

	t.Run("events become a graph", func(t *testing.T) {
		waitFor(t, 30*time.Second, "all credentials in the graph", func() (bool, string) {
			g := fetchGraph(t, alice)
			return g.count("Credential") == len(samples), fmt.Sprintf("%d credentials", g.count("Credential"))
		})
		g := fetchGraph(t, alice)
		if g.count("User") != 1 || g.count("Claim") == 0 {
			t.Fatalf("graph: %d users, %d claims", g.count("User"), g.count("Claim"))
		}
	})

	t.Run("already-expired credential is expired on arrival", func(t *testing.T) {
		g := fetchGraph(t, alice)
		expiredClaims := map[string]bool{}
		for _, n := range g.Nodes {
			if n.NodeType == "Credential" && n.Properties["expiration_date"] == "2025-02-01T00:00:00Z" {
				if n.Properties["status"] != "expired" {
					t.Errorf("expired credential has status %v", n.Properties["status"])
				}
				for _, e := range g.Edges {
					if e.EdgeType == "SUPPORTS" && e.SourceID == n.NodeID {
						expiredClaims[e.TargetID] = true
					}
				}
			}
		}
		if len(expiredClaims) == 0 {
			t.Fatal("expired credential or its claims not found")
		}
		for _, c := range fetchConflicts(t, alice) {
			if expiredClaims[c.ClaimAID] || expiredClaims[c.ClaimBID] {
				t.Errorf("conflict %s (%s) involves an expired claim", c.ConflictID, c.Attribute)
			}
		}
	})

	t.Run("users only see their own graph", func(t *testing.T) {
		if g := fetchGraph(t, bob); g.count("Claim") != 0 {
			t.Errorf("bob sees %d claims", g.count("Claim"))
		}
		claimID := ""
		for _, n := range fetchGraph(t, alice).Nodes {
			if n.NodeType == "Claim" {
				claimID = n.NodeID
				break
			}
		}
		var data struct {
			Node *graphNode `json:"node"`
		}
		gql(t, bob, `query($id: String!) { node(nodeId: $id) { nodeId } }`, map[string]any{"id": claimID}, &data)
		if data.Node != nil {
			t.Errorf("bob can read alice's claim %s", claimID)
		}
		errs := gql(t, bob, `query($u: String) { identityGraph(userId: $u) { nodeCount } }`, map[string]any{"u": alice.ID}, nil)
		if len(errs) == 0 || errs[0].Code() != "FORBIDDEN" {
			t.Errorf("asking for alice's graph as bob: errors %+v, want FORBIDDEN", errs)
		}
	})

	t.Run("conflict resolves exactly once under concurrent clicks", func(t *testing.T) {
		conflicts := fetchConflicts(t, alice)
		if len(conflicts) == 0 {
			t.Fatal("expected at least one conflict among the active samples")
		}
		c := conflicts[0]
		const mutation = `mutation($c: String!, $p: String!) { resolveConflict(conflictId: $c, preferredClaimId: $p) }`

		errs := gql(t, alice, mutation, map[string]any{"c": c.ConflictID, "p": "not-a-claim"}, nil)
		if len(errs) == 0 || errs[0].Code() != "BAD_USER_INPUT" {
			t.Errorf("preferring a claim outside the conflict: %+v, want BAD_USER_INPUT", errs)
		}
		var missing struct {
			ResolveConflict bool `json:"resolveConflict"`
		}
		if errs := gql(t, alice, mutation, map[string]any{"c": "no-such-conflict", "p": c.ClaimAID}, &missing); len(errs) > 0 || missing.ResolveConflict {
			t.Errorf("resolving a missing conflict: %v %+v, want false", missing.ResolveConflict, errs)
		}
		if errs := gql(t, bob, mutation, map[string]any{"c": c.ConflictID, "p": c.ClaimAID}, &missing); len(errs) > 0 || missing.ResolveConflict {
			t.Errorf("bob resolving alice's conflict: %v %+v, want false", missing.ResolveConflict, errs)
		}

		const clicks = 8
		var wg sync.WaitGroup
		var mu sync.Mutex
		wins, alreadyResolved := 0, 0
		var unexpected []string
		for range clicks {
			wg.Go(func() {
				var data struct {
					ResolveConflict bool `json:"resolveConflict"`
				}
				errs := gql(t, alice, mutation, map[string]any{"c": c.ConflictID, "p": c.ClaimAID}, &data)
				mu.Lock()
				defer mu.Unlock()
				switch {
				case len(errs) == 0 && data.ResolveConflict:
					wins++
				case len(errs) == 1 && errs[0].Code() == "ALREADY_RESOLVED":
					alreadyResolved++
				default:
					unexpected = append(unexpected, fmt.Sprintf("%v %+v", data.ResolveConflict, errs))
				}
			})
		}
		wg.Wait()
		if wins != 1 || alreadyResolved != clicks-1 || len(unexpected) > 0 {
			t.Fatalf("wins=%d alreadyResolved=%d unexpected=%v; want 1, %d, none", wins, alreadyResolved, unexpected, clicks-1)
		}
		for _, left := range fetchConflicts(t, alice) {
			if left.ConflictID == c.ConflictID {
				t.Error("resolved conflict is still listed")
			}
		}
		var events struct {
			Events []struct {
				SourceType string `json:"source_type"`
			} `json:"events"`
		}
		doJSON(t, http.MethodGet, ingestURL+"/api/v1/events", alice.Token, nil, nil, &events)
		decisions := 0
		for _, e := range events.Events {
			if e.SourceType == "DECISION" {
				decisions++
			}
		}
		if decisions != 1 {
			t.Errorf("audit log holds %d decisions, want exactly 1", decisions)
		}
	})

	t.Run("internal decision endpoint needs a service signature", func(t *testing.T) {
		body := map[string]string{"user_id": alice.ID, "conflict_id": "c", "claim_a_id": "a", "claim_b_id": "b", "preferred_claim_id": "a"}
		if status := doJSON(t, http.MethodPost, ingestURL+"/internal/v1/decisions", alice.Token, nil, body, nil); status != http.StatusUnauthorized {
			t.Errorf("unsigned call with a user token: status %d, want 401", status)
		}
	})

	t.Run("ingest survives a broker outage", func(t *testing.T) {
		before := fetchGraph(t, alice).count("Credential")
		docker(t, "stop", "uigs-rabbitmq")
		t.Cleanup(func() { docker(t, "start", "uigs-rabbitmq") })

		status, res := ingest(t, alice, simpleVC("outage-"+randomHex(3)), "")
		if status != http.StatusCreated {
			t.Fatalf("ingest while broker is down: status %d %+v; the outbox should accept it", status, res)
		}
		docker(t, "start", "uigs-rabbitmq")
		// Relay and consumer back off up to a minute each while the broker is down.
		waitFor(t, 3*time.Minute, "event delivered after broker restart", func() (bool, string) {
			n := fetchGraph(t, alice).count("Credential")
			return n == before+1, fmt.Sprintf("%d credentials, want %d", n, before+1)
		})
	})

	t.Run("graph rebuilds from the audit log", func(t *testing.T) {
		before := fetchGraph(t, alice)
		want, wantIDs := signature(before), nodeIDs(before)
		wantConflicts := len(fetchConflicts(t, alice))

		cypher(t, fmt.Sprintf(`MATCH (u:User {node_id: '%s'})
			OPTIONAL MATCH (u)<-[:BELONGS_TO]-(c)
			OPTIONAL MATCH (c)-[:SUPPORTS]->(cl)
			DETACH DELETE u, c, cl`, alice.ID))
		// An out-of-band wipe must also retire the cached graph, or reads stay stale for a minute.
		docker(t, "exec", "uigs-redis", "redis-cli", "INCR", "graphver:"+alice.ID)
		if out := cypher(t, fmt.Sprintf(`MATCH (u:User {node_id: '%s'}) RETURN count(u) AS n`, alice.ID)); !strings.Contains(out, "\n0") {
			t.Fatalf("wipe left alice's user node in Neo4j: %s", out)
		}
		if g := fetchGraph(t, alice); len(g.Nodes) != 0 {
			t.Fatalf("API still shows %d nodes after the wipe", len(g.Nodes))
		}

		docker(t, "exec", "uigs-ingestion", "./main", "replay", "--user", alice.ID)
		waitFor(t, 60*time.Second, "replayed graph to match", func() (bool, string) {
			got := signature(fetchGraph(t, alice))
			return slices.Equal(got, want), diff(want, got)
		})
		if got := nodeIDs(fetchGraph(t, alice)); !slices.Equal(got, wantIDs) {
			t.Errorf("rebuilt graph has different node ids:\n got %v\nwant %v", got, wantIDs)
		}
		// Decisions are replayed after the events they refer to; wait for them too.
		waitFor(t, 30*time.Second, "resolutions to be replayed", func() (bool, string) {
			got := len(fetchConflicts(t, alice))
			return got == wantConflicts, fmt.Sprintf("%d unresolved conflicts, want %d", got, wantConflicts)
		})
	})
}

// signature describes a graph without its random node ids, so a rebuilt graph can be compared.
func signature(g identityGraph) []string {
	label := map[string]string{}
	for _, n := range g.Nodes {
		p := n.Properties
		switch n.NodeType {
		case "Credential":
			label[n.NodeID] = fmt.Sprintf("Credential{%v %v %v %v}", p["issuer"], p["credential_type"], p["expiration_date"], p["status"])
		case "Claim":
			label[n.NodeID] = fmt.Sprintf("Claim{%v=%v %v}", p["attribute"], p["value"], p["status"])
		default:
			label[n.NodeID] = n.NodeType
		}
	}
	out := make([]string, 0, len(g.Nodes)+len(g.Edges))
	for _, l := range label {
		out = append(out, l)
	}
	for _, e := range g.Edges {
		out = append(out, fmt.Sprintf("%s -%s-> %s", label[e.SourceID], e.EdgeType, label[e.TargetID]))
	}
	sort.Strings(out)
	return out
}

func nodeIDs(g identityGraph) []string {
	ids := make([]string, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		ids = append(ids, n.NodeID)
	}
	sort.Strings(ids)
	return ids
}

func diff(want, got []string) string {
	count := map[string]int{}
	for _, s := range want {
		count[s]++
	}
	for _, s := range got {
		count[s]--
	}
	var lines []string
	for s, n := range count {
		if n > 0 {
			lines = append(lines, fmt.Sprintf("missing %dx %s", n, s))
		} else if n < 0 {
			lines = append(lines, fmt.Sprintf("extra %dx %s", -n, s))
		}
	}
	sort.Strings(lines)
	if len(lines) > 5 {
		lines = append(lines[:5], fmt.Sprintf("... %d more", len(lines)-5))
	}
	return strings.Join(lines, "; ")
}
