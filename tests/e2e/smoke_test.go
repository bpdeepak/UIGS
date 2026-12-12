package e2e

import (
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"
)

// coldStart covers a free-tier service waking up (Render ~1 min) plus a sleeping database.
const coldStart = 3 * time.Minute

// TestSmoke checks a deployed stack with nothing but its public HTTP APIs.
func TestSmoke(t *testing.T) {
	if os.Getenv("UIGS_SMOKE") == "" {
		t.Skip("set UIGS_SMOKE=1 and the stack URLs (make smoke)")
	}
	httpClient.Timeout = 2 * time.Minute

	for _, url := range []string{ingestURL + "/ready", graphURL + "/ready"} {
		waitFor(t, coldStart, url+" to be ready", func() (bool, string) {
			status, err := probe(url)
			return status == http.StatusOK, fmt.Sprintf("status %d, err %v", status, err)
		})
	}

	t.Run("demo sign-in works", func(t *testing.T) {
		var resp struct {
			AccessToken string `json:"access_token"`
		}
		if status := doJSON(t, http.MethodPost, ingestURL+"/api/v1/auth/demo", "", nil, nil, &resp); status != http.StatusOK || resp.AccessToken == "" {
			t.Fatalf("demo: status %d", status)
		}
	})

	t.Run("an ingested credential reaches the graph", func(t *testing.T) {
		u := register(t)
		if status, _ := ingest(t, u, simpleVC("Smoke Test"), ""); status != http.StatusCreated {
			t.Fatalf("ingest: status %d", status)
		}
		waitFor(t, coldStart, "the credential in the graph", func() (bool, string) {
			g := fetchGraph(t, u)
			return g.count("Credential") == 1, fmt.Sprintf("%d nodes", len(g.Nodes))
		})
	})
}

// probe reports a GET's status without failing the test, for polling a waking service.
func probe(url string) (int, error) {
	resp, err := httpClient.Get(url)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}
