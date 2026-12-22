package e2e

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

var (
	ingestURL     = envOr("UIGS_INGEST_URL", "http://localhost:8081")
	graphURL      = envOr("UIGS_GRAPH_URL", "http://localhost:8082")
	neo4jPassword = envOr("NEO4J_PASSWORD", "neo4j_password_2024")
	httpClient    = &http.Client{Timeout: 30 * time.Second}
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// user is a freshly registered account, so every run starts from an empty graph.
type user struct {
	ID    string
	Token string
}

// register creates a fresh account, so a test starts from an empty graph.
//
// The API allows five registrations a minute from one IP, and the suite needs more
// than that as it grows. The limit is worth keeping, so a 429 is waited out here
// instead of being worked around: the handler sends Retry-After: 60 and its window
// is a minute, so a minute is the wait.
func register(t *testing.T) user {
	t.Helper()
	body := map[string]string{"email": "e2e-" + randomHex(6) + "@uigs.test", "password": "e2e-password-" + randomHex(4)}
	var resp struct {
		AccessToken string `json:"access_token"`
		UserID      string `json:"user_id"`
	}
	const attempts = 3
	for attempt := 1; ; attempt++ {
		status := doJSON(t, http.MethodPost, ingestURL+"/api/v1/auth/register", "", nil, body, &resp)
		if status == http.StatusTooManyRequests && attempt < attempts {
			t.Logf("register: rate limited, waiting a minute for the window to pass (attempt %d of %d)", attempt, attempts)
			time.Sleep(61 * time.Second)
			continue
		}
		if status != http.StatusCreated || resp.AccessToken == "" || resp.UserID == "" {
			t.Fatalf("register: status %d, response %+v", status, resp)
		}
		return user{ID: resp.UserID, Token: resp.AccessToken}
	}
}

// doJSON sends a JSON request and decodes a JSON response into out (if non-nil).
func doJSON(t *testing.T, method, url, token string, headers map[string]string, in, out any) int {
	t.Helper()
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("encoding request: %v", err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatalf("building request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := httpClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("reading %s: %v", url, err)
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("decoding %s response %q: %v", url, raw, err)
		}
	}
	return res.StatusCode
}

type ingestResult struct {
	EventID string `json:"event_id"`
	Status  string `json:"status"`
}

func ingest(t *testing.T, u user, payload json.RawMessage, idemKey string) (int, ingestResult) {
	t.Helper()
	headers := map[string]string{}
	if idemKey != "" {
		headers["Idempotency-Key"] = idemKey
	}
	var res ingestResult
	status := doJSON(t, http.MethodPost, ingestURL+"/api/v1/ingest", u.Token, headers,
		map[string]any{"source_type": "VC", "payload": payload}, &res)
	return status, res
}

type gqlError struct {
	Message    string         `json:"message"`
	Extensions map[string]any `json:"extensions"`
}

func (e gqlError) Code() string {
	c, _ := e.Extensions["code"].(string)
	return c
}

// gql runs a query and returns its data and errors; transport failures are fatal.
func gql(t *testing.T, u user, query string, vars map[string]any, data any) []gqlError {
	t.Helper()
	var resp struct {
		Data   json.RawMessage `json:"data"`
		Errors []gqlError      `json:"errors"`
	}
	status := doJSON(t, http.MethodPost, graphURL+"/graphql", u.Token, nil,
		map[string]any{"query": query, "variables": vars}, &resp)
	if status != http.StatusOK && len(resp.Errors) == 0 {
		t.Fatalf("graphql: status %d", status)
	}
	if data != nil && len(resp.Data) > 0 && string(resp.Data) != "null" {
		if err := json.Unmarshal(resp.Data, data); err != nil {
			t.Fatalf("decoding graphql data %s: %v", resp.Data, err)
		}
	}
	return resp.Errors
}

type graphNode struct {
	NodeID     string         `json:"nodeId"`
	NodeType   string         `json:"nodeType"`
	Properties map[string]any `json:"properties"`
}

type graphEdge struct {
	EdgeType string `json:"edgeType"`
	SourceID string `json:"sourceId"`
	TargetID string `json:"targetId"`
}

type identityGraph struct {
	Nodes []graphNode `json:"nodes"`
	Edges []graphEdge `json:"edges"`
}

func (g identityGraph) count(nodeType string) int {
	n := 0
	for _, node := range g.Nodes {
		if node.NodeType == nodeType {
			n++
		}
	}
	return n
}

const graphQuery = `{ identityGraph { nodes { nodeId nodeType properties } edges { edgeType sourceId targetId } } }`

func fetchGraph(t *testing.T, u user) identityGraph {
	t.Helper()
	var data struct {
		IdentityGraph identityGraph `json:"identityGraph"`
	}
	if errs := gql(t, u, graphQuery, nil, &data); len(errs) > 0 {
		t.Fatalf("identityGraph: %v", errs)
	}
	return data.IdentityGraph
}

type conflict struct {
	ConflictID  string `json:"conflictId"`
	Attribute   string `json:"attribute"`
	ClaimAID    string `json:"claimAId"`
	ClaimAValue string `json:"claimAValue"`
	ClaimBID    string `json:"claimBId"`
	ClaimBValue string `json:"claimBValue"`
}

func fetchConflicts(t *testing.T, u user) []conflict {
	t.Helper()
	var data struct {
		Conflicts []conflict `json:"conflicts"`
	}
	q := `{ conflicts { conflictId attribute claimAId claimAValue claimBId claimBValue } }`
	if errs := gql(t, u, q, nil, &data); len(errs) > 0 {
		t.Fatalf("conflicts: %v", errs)
	}
	return data.Conflicts
}

// waitFor polls cond until it reports done, instead of sleeping a guessed amount.
func waitFor(t *testing.T, timeout time.Duration, what string, cond func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	last := ""
	for time.Now().Before(deadline) {
		done, state := cond()
		if done {
			return
		}
		last = state
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("timed out after %s waiting for %s; last state: %s", timeout, what, last)
}

func docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func cypher(t *testing.T, query string) string {
	t.Helper()
	return docker(t, "exec", "uigs-neo4j", "cypher-shell", "-u", "neo4j", "-p", neo4jPassword, query)
}

func readSample(t *testing.T, name string) json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile("../../data/samples/" + name)
	if err != nil {
		t.Fatalf("reading sample: %v", err)
	}
	return raw
}

func simpleVC(name string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{
		"@context": ["https://www.w3.org/2018/credentials/v1"],
		"type": ["VerifiableCredential"],
		"issuer": "did:example:e2e",
		"issuanceDate": "2026-01-01T00:00:00Z",
		"credentialSubject": {"nickname": %q}
	}`, name))
}
