package e2e

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"
)

var internalSecret = envOr("INTERNAL_HMAC_SECRET", "dev_only_internal_secret_change_me_0123456789")

// signedPost signs like pkg/auth and .github/workflows/demo-reset.yml:
// HMAC-SHA256 over "ts\nmethod\npath\nsha256hex(body)".
func signedPost(t *testing.T, rawURL string, body []byte) int {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	bodyHash := sha256.Sum256(body)
	mac := hmac.New(sha256.New, []byte(internalSecret))
	fmt.Fprintf(mac, "%s\n%s\n%s\n%x", ts, http.MethodPost, u.Path, bodyHash)

	req, err := http.NewRequest(http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-UIGS-Timestamp", ts)
	req.Header.Set("X-UIGS-Signature", hex.EncodeToString(mac.Sum(nil)))
	resp, err := httpClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", rawURL, err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func signInDemo(t *testing.T) user {
	t.Helper()
	var resp struct {
		AccessToken string `json:"access_token"`
		UserID      string `json:"user_id"`
	}
	if status := doJSON(t, http.MethodPost, ingestURL+"/api/v1/auth/demo", "", nil, nil, &resp); status != http.StatusOK {
		t.Fatalf("demo sign-in: status %d", status)
	}
	return user{ID: resp.UserID, Token: resp.AccessToken}
}

func resetBody(t *testing.T) []byte {
	t.Helper()
	creds := make([]json.RawMessage, 0, len(samples))
	for _, name := range samples {
		creds = append(creds, readSample(t, name))
	}
	body, err := json.Marshal(map[string]any{"credentials": creds})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// TestDemoReset swaps the demo graph for the samples, atomically and repeatably.
func TestDemoReset(t *testing.T) {
	if os.Getenv("UIGS_E2E") == "" {
		t.Skip("needs the local Compose stack: UIGS_E2E=1")
	}
	demo := signInDemo(t)
	// Something extra in the demo account, which the reset must remove.
	if status, _ := ingest(t, demo, simpleVC("visitor-"+randomHex(3)), ""); status != http.StatusCreated {
		t.Fatalf("ingest: status %d", status)
	}

	// Each reset is done once the samples are back under fresh ids, so a stale read can't pass.
	reset := func(t *testing.T, previous []string) identityGraph {
		t.Helper()
		if status := signedPost(t, ingestURL+"/internal/v1/demo/reset", resetBody(t)); status != http.StatusCreated {
			t.Fatalf("reset: status %d", status)
		}
		var g identityGraph
		waitFor(t, 60*time.Second, "the demo graph to hold exactly the samples", func() (bool, string) {
			g = fetchGraph(t, demo)
			done := g.count("Credential") == len(samples) && !hasVisitor(g) && !slices.Equal(nodeIDs(g), previous)
			return done, fmt.Sprintf("%d credentials", g.count("Credential"))
		})
		return g
	}

	first := reset(t, nodeIDs(fetchGraph(t, demo)))
	second := reset(t, nodeIDs(first))
	if want, got := signature(first), signature(second); !slices.Equal(want, got) {
		t.Errorf("two resets built different graphs:\n%s", diff(want, got))
	}

	t.Run("unsigned resets are refused", func(t *testing.T) {
		status := doJSON(t, http.MethodPost, ingestURL+"/internal/v1/demo/reset", "", nil, map[string]any{"credentials": []any{}}, nil)
		if status != http.StatusUnauthorized {
			t.Fatalf("status %d, want 401", status)
		}
	})

	t.Run("replay rebuilds the post-reset graph", func(t *testing.T) {
		cypher(t, fmt.Sprintf(`MATCH (u:User {node_id: '%s'})
			OPTIONAL MATCH (u)<-[:BELONGS_TO]-(c)
			OPTIONAL MATCH (c)-[:SUPPORTS]->(cl)
			DETACH DELETE u, c, cl`, demo.ID))
		docker(t, "exec", "uigs-redis", "redis-cli", "INCR", "graphver:"+demo.ID)
		if g := fetchGraph(t, demo); len(g.Nodes) != 0 {
			t.Fatalf("wipe left %d nodes", len(g.Nodes))
		}
		docker(t, "exec", "uigs-ingestion", "./main", "replay", "--user", demo.ID)
		waitFor(t, 60*time.Second, "replayed demo graph to match", func() (bool, string) {
			got := nodeIDs(fetchGraph(t, demo))
			return slices.Equal(got, nodeIDs(second)), fmt.Sprintf("%d nodes", len(got))
		})
	})
}

func hasVisitor(g identityGraph) bool {
	for _, n := range g.Nodes {
		if v, ok := n.Properties["value"].(string); ok && len(v) > 8 && v[:8] == "visitor-" {
			return true
		}
	}
	return false
}
