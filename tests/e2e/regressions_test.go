package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"
)

func emailVC(email, expires string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{
		"@context": "https://www.w3.org/2018/credentials/v1",
		"type": "EmailCredential",
		"issuer": "did:example:e2e",
		"issuanceDate": "2026-01-01",
		"expirationDate": %q,
		"credentialSubject": {"email": %q}
	}`, expires, email))
}

func mustIngest(t *testing.T, u user, payload json.RawMessage) {
	t.Helper()
	if status, res := ingest(t, u, payload, ""); status != http.StatusCreated {
		t.Fatalf("ingest: status %d %+v", status, res)
	}
}

func waitForCredentials(t *testing.T, u user, want int) {
	t.Helper()
	waitFor(t, 30*time.Second, "credentials in the graph", func() (bool, string) {
		n := fetchGraph(t, u).count("Credential")
		return n == want, fmt.Sprintf("%d credentials, want %d", n, want)
	})
}

func TestRegressions(t *testing.T) {
	if os.Getenv("UIGS_E2E") == "" {
		t.Skip("needs the local Compose stack: UIGS_E2E=1")
	}

	t.Run("uploading the same credential twice adds it once", func(t *testing.T) {
		u := register(t)
		mustIngest(t, u, emailVC("a@example.com", ""))
		mustIngest(t, u, emailVC("a@example.com", ""))
		mustIngest(t, u, emailVC("b@example.com", "")) // applied last, so the repeat was already handled
		waitFor(t, 30*time.Second, "the last upload", func() (bool, string) {
			return len(fetchConflicts(t, u)) > 0, "no conflict yet"
		})
		if n, c := fetchGraph(t, u).count("Credential"), len(fetchConflicts(t, u)); n != 2 || c != 1 {
			t.Errorf("%d credentials and %d conflicts, want 2 and 1", n, c)
		}
	})

	t.Run("a settled conflict says which claim was kept", func(t *testing.T) {
		u := register(t)
		mustIngest(t, u, emailVC("a@example.com", ""))
		mustIngest(t, u, emailVC("b@example.com", ""))
		waitForCredentials(t, u, 2)
		c := fetchConflicts(t, u)[0]
		gql(t, u, `mutation($c: String!, $p: String!) { resolveConflict(conflictId: $c, preferredClaimId: $p) }`,
			map[string]any{"c": c.ConflictID, "p": c.ClaimBID}, nil)
		var data struct {
			IdentityGraph struct {
				Edges []struct {
					EdgeID           string  `json:"edgeId"`
					PreferredClaimID *string `json:"preferredClaimId"`
				} `json:"edges"`
			} `json:"identityGraph"`
		}
		gql(t, u, `{ identityGraph { edges { edgeId preferredClaimId } } }`, nil, &data)
		for _, e := range data.IdentityGraph.Edges {
			if (e.EdgeID == c.ConflictID) != (e.PreferredClaimID != nil && *e.PreferredClaimID == c.ClaimBID) {
				t.Errorf("edge %s has preferredClaimId %v", e.EdgeID, e.PreferredClaimID)
			}
		}
	})

	t.Run("a conflict closes when one side expires", func(t *testing.T) {
		u := register(t)
		mustIngest(t, u, emailVC("a@example.com", time.Now().Add(8*time.Second).UTC().Format(time.RFC3339)))
		mustIngest(t, u, emailVC("b@example.com", ""))
		waitForCredentials(t, u, 2)
		if n := len(fetchConflicts(t, u)); n != 1 {
			t.Fatalf("%d conflicts before expiry, want 1", n)
		}
		// The expiry scheduler ticks once a minute.
		waitFor(t, 90*time.Second, "the conflict to close", func() (bool, string) {
			n := len(fetchConflicts(t, u))
			return n == 0, fmt.Sprintf("%d conflicts", n)
		})
	})
}

// refresh exchanges a refresh token and returns the new one ("" unless the status is 200).
func refresh(t *testing.T, path, token string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ingestURL+"/api/v1/auth/"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: "uigs_refresh", Value: token})
	res, err := httpClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	for _, c := range res.Cookies() {
		if c.Name == "uigs_refresh" {
			return res.StatusCode, c.Value
		}
	}
	return res.StatusCode, ""
}

func TestRefreshFromTwoTabs(t *testing.T) {
	if os.Getenv("UIGS_E2E") == "" {
		t.Skip("needs the local Compose stack: UIGS_E2E=1")
	}
	status, token := refresh(t, "demo", "")
	if status != http.StatusOK || token == "" {
		t.Fatalf("demo sign-in: status %d", status)
	}
	var wg sync.WaitGroup
	next := make([]string, 2)
	for i := range next {
		wg.Go(func() {
			var s int
			if s, next[i] = refresh(t, "refresh", token); s != http.StatusOK {
				t.Errorf("tab %d: status %d", i, s)
			}
		})
	}
	wg.Wait()
	for i, tok := range next {
		if s, _ := refresh(t, "refresh", tok); s != http.StatusOK {
			t.Errorf("tab %d could not refresh again: status %d", i, s)
		}
	}
	// Signing out must still end the session at once, grace period or not.
	_, last := refresh(t, "refresh", next[0])
	refresh(t, "logout", last)
	for _, old := range []string{token, next[0], next[1], last} {
		if s, _ := refresh(t, "refresh", old); s != http.StatusUnauthorized {
			t.Errorf("refresh after logout: status %d, want 401", s)
		}
	}
}
