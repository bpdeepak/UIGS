package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/uigs/graph-engine/internal/decisions"
	"github.com/uigs/graph-engine/internal/gql"
	"github.com/uigs/graph-engine/internal/graph"
	"github.com/uigs/pkg/auth"
	"github.com/uigs/pkg/models"
)

// Query strings copied verbatim from services/frontend/src/lib/graphql-client.ts.
const (
	frontendIdentityGraph = `
  query GetIdentityGraph($userId: String) {
    identityGraph(userId: $userId) {
      nodeCount
      edgeCount
      nodes { nodeId nodeType properties }
      edges { edgeId edgeType sourceId targetId confidence }
    }
  }`
	frontendConflicts = `
  query GetConflicts($userId: String) {
    conflicts(userId: $userId) { conflictId attribute claimAId claimAValue claimBId claimBValue }
  }`
	frontendHealth  = `query GetHealth { health { status neo4j rabbitmq timestamp } }`
	frontendProcess = `
  mutation ProcessPendingEvents($maxMessages: Int!) {
    processPendingEvents(maxMessages: $maxMessages) { success messagesProcessed errors }
  }`
	frontendResolve = `
  mutation ResolveConflict($conflictId: String!, $preferredClaimId: String!) {
    resolveConflict(conflictId: $conflictId, preferredClaimId: $preferredClaimId)
  }`
	nodeQuery = `query Node($id: String!) { node(nodeId: $id) { nodeId } }`
)

const (
	anonUser   = "demo-user"
	testSecret = "test_secret_that_is_at_least_32_bytes!"
)

type fakeStore struct {
	pingErr     error
	graphUser   string
	conflictFor string
	nodeLookup  [2]string
	resolved    [3]string
	resolveErr  error
	checkErr    error
}

func (f *fakeStore) Ping(context.Context) error { return f.pingErr }

func (f *fakeStore) UserGraph(_ context.Context, userID string) (graph.UserGraph, error) {
	f.graphUser = userID
	return graph.UserGraph{
		Nodes: []graph.Node{
			{ID: "u1", Type: "User", Properties: map[string]any{"node_id": "u1"}},
			{ID: "c1", Type: "Claim", Properties: map[string]any{"attribute": "dob", "value": "1990-01-01"}},
		},
		Edges: []graph.Edge{{ID: "e1", Type: "SUPPORTS", SourceID: "cr1", TargetID: "c1", Confidence: 1}},
	}, nil
}

func (f *fakeStore) NodeByID(_ context.Context, userID, nodeID string) (*graph.Node, error) {
	f.nodeLookup = [2]string{userID, nodeID}
	return nil, nil
}

func (f *fakeStore) Conflicts(_ context.Context, userID string) ([]graph.Conflict, error) {
	f.conflictFor = userID
	return []graph.Conflict{{ID: "x1", Attribute: "dob", ClaimAID: "a", ClaimAValue: "1990", ClaimBID: "b", ClaimBValue: "1991"}}, nil
}

func (f *fakeStore) CheckResolvable(_ context.Context, userID, id, preferred string) (graph.ConflictRef, error) {
	if f.checkErr != nil {
		return graph.ConflictRef{}, f.checkErr
	}
	// The canonical id differs from the requested one, as for legacy element ids.
	return graph.ConflictRef{ID: "canonical-" + id, ClaimAID: "a", ClaimBID: "b"}, nil
}

type fakeRecorder struct {
	err      error
	userID   string
	recorded *models.Decision
}

func (f *fakeRecorder) Record(_ context.Context, userID string, d models.Decision) error {
	f.userID, f.recorded = userID, &d
	return f.err
}

func (f *fakeStore) ResolveConflict(_ context.Context, userID, id, preferred string) error {
	f.resolved = [3]string{userID, id, preferred}
	return f.resolveErr
}

type fakeQueue struct {
	connected bool
	drained   int
	drainErr  error
}

func (f *fakeQueue) Connected() bool { return f.connected }

func (f *fakeQueue) Drain(_ context.Context, max int) (int, error) {
	f.drained = max
	return 2, f.drainErr
}

type fakeCache struct{ invalidated []string }

func (f *fakeCache) Load(ctx context.Context, _ string, load func(context.Context) (graph.UserGraph, error)) (graph.UserGraph, error) {
	return load(ctx)
}
func (f *fakeCache) Invalidate(_ context.Context, userID string) {
	f.invalidated = append(f.invalidated, userID)
}

type testServer struct {
	*httptest.Server
	tokens *auth.Tokens
}

// newTestServer allows anonymous requests (as anonUser) unless strict is set.
func newTestServer(t *testing.T, store *fakeStore, queue *fakeQueue, strict bool) testServer {
	t.Helper()
	return newTestServerWith(t, &gql.Resolver{Store: store, Queue: queue, Cache: &fakeCache{}, ManualProcessing: true}, strict)
}

func newTestServerWith(t *testing.T, res *gql.Resolver, strict bool) testServer {
	t.Helper()
	tokens, err := auth.NewTokens(testSecret, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{Tokens: tokens, AllowedOrigins: []string{"http://localhost:3000"}}
	if !strict {
		opts.Auth.AnonymousUserID = anonUser
	}
	srv := httptest.NewServer(NewRouter(res, opts, slog.New(slog.NewTextHandler(io.Discard, nil))))
	t.Cleanup(srv.Close)
	return testServer{Server: srv, tokens: tokens}
}

// doGraphQL posts a query and returns the HTTP status and decoded body.
func doGraphQL(t *testing.T, url, token, query string, vars map[string]any) (int, map[string]any) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, url+"/graphql", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, out
}

func postGraphQL(t *testing.T, url, query string, vars map[string]any) map[string]any {
	t.Helper()
	_, out := doGraphQL(t, url, "", query, vars)
	if errs, ok := out["errors"]; ok {
		t.Fatalf("graphql errors: %v", errs)
	}
	return out["data"].(map[string]any)
}

func errorCode(t *testing.T, out map[string]any) string {
	t.Helper()
	errs, ok := out["errors"].([]any)
	if !ok || len(errs) == 0 {
		t.Fatalf("expected a GraphQL error, got %v", out)
	}
	ext, _ := errs[0].(map[string]any)["extensions"].(map[string]any)
	code, _ := ext["code"].(string)
	return code
}

func TestFrontendContract_IdentityGraph(t *testing.T) {
	store := &fakeStore{}
	srv := newTestServer(t, store, &fakeQueue{connected: true}, false)

	data := postGraphQL(t, srv.URL, frontendIdentityGraph, nil)
	g := data["identityGraph"].(map[string]any)

	if g["nodeCount"].(float64) != 2 || g["edgeCount"].(float64) != 1 {
		t.Errorf("counts = %v/%v, want 2/1", g["nodeCount"], g["edgeCount"])
	}
	claim := g["nodes"].([]any)[1].(map[string]any)
	if claim["nodeType"] != "Claim" || claim["properties"].(map[string]any)["value"] != "1990-01-01" {
		t.Errorf("claim node = %v", claim)
	}
	edge := g["edges"].([]any)[0].(map[string]any)
	if edge["edgeType"] != "SUPPORTS" || edge["targetId"] != "c1" {
		t.Errorf("edge = %v", edge)
	}
	if store.graphUser != anonUser {
		t.Errorf("user = %q, want the authenticated user", store.graphUser)
	}

	// Old clients pass their own id; that is still accepted.
	postGraphQL(t, srv.URL, frontendIdentityGraph, map[string]any{"userId": anonUser})
}

func TestFrontendContract_Conflicts(t *testing.T) {
	store := &fakeStore{}
	srv := newTestServer(t, store, &fakeQueue{connected: true}, false)

	data := postGraphQL(t, srv.URL, frontendConflicts, nil)
	c := data["conflicts"].([]any)[0].(map[string]any)
	want := map[string]any{"conflictId": "x1", "attribute": "dob", "claimAId": "a", "claimAValue": "1990", "claimBId": "b", "claimBValue": "1991"}
	for k, v := range want {
		if c[k] != v {
			t.Errorf("%s = %v, want %v", k, c[k], v)
		}
	}
	if store.conflictFor != anonUser {
		t.Errorf("conflicts loaded for %q", store.conflictFor)
	}
}

func TestFrontendContract_Mutations(t *testing.T) {
	store := &fakeStore{}
	queue := &fakeQueue{connected: true}
	srv := newTestServer(t, store, queue, false)

	data := postGraphQL(t, srv.URL, frontendProcess, map[string]any{"maxMessages": 5})
	pr := data["processPendingEvents"].(map[string]any)
	if pr["success"] != true || pr["messagesProcessed"].(float64) != 2 || queue.drained != 5 {
		t.Errorf("processPendingEvents = %v (drained %d)", pr, queue.drained)
	}

	queue.drainErr = errors.New("broker down")
	pr = postGraphQL(t, srv.URL, frontendProcess, map[string]any{"maxMessages": 5})["processPendingEvents"].(map[string]any)
	if pr["success"] != false || len(pr["errors"].([]any)) != 1 {
		t.Errorf("failed drain = %v, want success=false with one error", pr)
	}

	data = postGraphQL(t, srv.URL, frontendResolve, map[string]any{"conflictId": "x1", "preferredClaimId": "a"})
	if data["resolveConflict"] != true || store.resolved != [3]string{anonUser, "canonical-x1", "a"} {
		t.Errorf("resolveConflict = %v, store saw %v", data["resolveConflict"], store.resolved)
	}
}

func TestResolveConflict_Errors(t *testing.T) {
	tests := []struct {
		name     string
		storeErr error
		wantCode string
		wantData any
	}{
		{"already resolved", graph.ErrAlreadyResolved, "ALREADY_RESOLVED", nil},
		{"claim not in conflict", graph.ErrNotInConflict, "BAD_USER_INPUT", nil},
		{"missing conflict", graph.ErrConflictNotFound, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{checkErr: tc.storeErr}
			srv := newTestServer(t, store, &fakeQueue{connected: true}, false)
			_, out := doGraphQL(t, srv.URL, "", frontendResolve, map[string]any{"conflictId": "x1", "preferredClaimId": "a"})
			if tc.wantCode != "" {
				if got := errorCode(t, out); got != tc.wantCode {
					t.Errorf("code = %q, want %q", got, tc.wantCode)
				}
				return
			}
			if got := out["data"].(map[string]any)["resolveConflict"]; got != tc.wantData {
				t.Errorf("resolveConflict = %v, want %v", got, tc.wantData)
			}
		})
	}
}

func TestAuth(t *testing.T) {
	store := &fakeStore{}
	srv := newTestServer(t, store, &fakeQueue{connected: true}, true)

	t.Run("no token is rejected", func(t *testing.T) {
		status, _ := doGraphQL(t, srv.URL, "", frontendIdentityGraph, nil)
		if status != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", status)
		}
		resp, err := http.Post(srv.URL+"/process", "application/json", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("/process status = %d, want 401", resp.StatusCode)
		}
	})

	t.Run("bearer token selects the user", func(t *testing.T) {
		token, err := srv.tokens.Issue("user-7", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		status, out := doGraphQL(t, srv.URL, token, frontendIdentityGraph, nil)
		if status != http.StatusOK || out["errors"] != nil || store.graphUser != "user-7" {
			t.Errorf("status=%d errors=%v user=%q", status, out["errors"], store.graphUser)
		}

		_, out = doGraphQL(t, srv.URL, token, nodeQuery, map[string]any{"id": "n1"})
		if out["errors"] != nil || store.nodeLookup != [2]string{"user-7", "n1"} {
			t.Errorf("node lookup = %v, errors %v; want scoped to user-7", store.nodeLookup, out["errors"])
		}
	})

	t.Run("another user's id is forbidden", func(t *testing.T) {
		token, _ := srv.tokens.Issue("user-7", time.Now())
		store.graphUser = ""
		_, out := doGraphQL(t, srv.URL, token, frontendIdentityGraph, map[string]any{"userId": "victim"})
		if code := errorCode(t, out); code != "FORBIDDEN" {
			t.Errorf("code = %q, want FORBIDDEN", code)
		}
		if store.graphUser != "" {
			t.Errorf("store was queried for %q", store.graphUser)
		}
	})

	t.Run("token signed with another secret is rejected", func(t *testing.T) {
		other, _ := auth.NewTokens("a_completely_different_secret_value!!", time.Minute)
		forged, _ := other.Issue("user-7", time.Now())
		if status, _ := doGraphQL(t, srv.URL, forged, frontendIdentityGraph, nil); status != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", status)
		}
	})
}

func TestHealthAndReadiness(t *testing.T) {
	tests := []struct {
		name       string
		pingErr    error
		connected  bool
		wantStatus string
		wantReady  int
	}{
		{"all up", nil, true, "healthy", http.StatusOK},
		{"neo4j down", errors.New("down"), true, "degraded", http.StatusServiceUnavailable},
		{"rabbit down", nil, false, "degraded", http.StatusServiceUnavailable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestServer(t, &fakeStore{pingErr: tc.pingErr}, &fakeQueue{connected: tc.connected}, false)

			h := postGraphQL(t, srv.URL, frontendHealth, nil)["health"].(map[string]any)
			if h["status"] != tc.wantStatus {
				t.Errorf("health.status = %v, want %v", h["status"], tc.wantStatus)
			}

			resp, err := http.Get(srv.URL + "/ready")
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != tc.wantReady {
				t.Errorf("/ready = %d, want %d", resp.StatusCode, tc.wantReady)
			}
		})
	}
}

func TestPlaygroundIsOffUnlessEnabled(t *testing.T) {
	srv := newTestServer(t, &fakeStore{}, &fakeQueue{connected: true}, false)
	resp, err := http.Get(srv.URL + "/playground")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("/playground = %d, want 404 when disabled", resp.StatusCode)
	}
}

func TestManualProcessing_Guards(t *testing.T) {
	queue := &fakeQueue{connected: true}
	srv := newTestServer(t, &fakeStore{}, queue, false)
	for _, n := range []int{0, -1, 101, 1_000_000} {
		_, out := doGraphQL(t, srv.URL, "", frontendProcess, map[string]any{"maxMessages": n})
		if code := errorCode(t, out); code != "BAD_USER_INPUT" {
			t.Errorf("maxMessages=%d: code %q, want BAD_USER_INPUT", n, code)
		}
	}
	if queue.drained != 0 {
		t.Errorf("queue drained %d with invalid sizes", queue.drained)
	}

	// Production leaves ManualProcessing off.
	tokens, _ := auth.NewTokens(testSecret, time.Minute)
	off := &gql.Resolver{Store: &fakeStore{}, Queue: queue}
	strict := httptest.NewServer(NewRouter(off, Options{Tokens: tokens}, slog.New(slog.NewTextHandler(io.Discard, nil))))
	t.Cleanup(strict.Close)
	token, _ := tokens.Issue("user-7", time.Now())
	_, out := doGraphQL(t, strict.URL, token, frontendProcess, map[string]any{"maxMessages": 5})
	if code := errorCode(t, out); code != "FORBIDDEN" {
		t.Errorf("disabled mutation code = %q, want FORBIDDEN", code)
	}
	req, _ := http.NewRequest(http.MethodPost, strict.URL+"/process", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("/process = %d, want 404 when disabled", resp.StatusCode)
	}
}

// Without a recorder (plain local run) the Neo4j compare-and-set picks the winner.
func TestResolveConflict_LostRaceWithoutRecorder(t *testing.T) {
	store := &fakeStore{resolveErr: graph.ErrAlreadyResolved}
	srv := newTestServer(t, store, &fakeQueue{connected: true}, false)
	_, out := doGraphQL(t, srv.URL, "", frontendResolve, map[string]any{"conflictId": "x1", "preferredClaimId": "a"})
	if got := errorCode(t, out); got != "ALREADY_RESOLVED" {
		t.Errorf("code = %q, want ALREADY_RESOLVED", got)
	}
}

func TestResolveConflict_RecordsDecisionFirst(t *testing.T) {
	resolve := map[string]any{"conflictId": "x1", "preferredClaimId": "a"}
	tests := []struct {
		name         string
		recordErr    error
		resolveErr   error
		wantData     any
		wantCode     string
		wantResolved bool
	}{
		{"recorded then applied", nil, nil, true, "", true},
		{"queued copy applied it first", nil, graph.ErrAlreadyResolved, true, "", true},
		{"neo4j hiccup after recording still succeeds", nil, errors.New("neo4j down"), true, "", true},
		{"another click won", decisions.ErrAlreadyDecided, nil, nil, "ALREADY_RESOLVED", false},
		{"ingestion unreachable", errors.New("connection refused"), nil, nil, "INTERNAL_SERVER_ERROR", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{resolveErr: tc.resolveErr}
			rec := &fakeRecorder{err: tc.recordErr}
			srv := newTestServerWith(t, &gql.Resolver{Store: store, Queue: &fakeQueue{connected: true}, Cache: &fakeCache{}, Decisions: rec}, false)

			_, out := doGraphQL(t, srv.URL, "", frontendResolve, resolve)
			if tc.wantCode != "" {
				if got := errorCode(t, out); got != tc.wantCode {
					t.Errorf("code = %q, want %q", got, tc.wantCode)
				}
			} else if got := out["data"].(map[string]any)["resolveConflict"]; got != tc.wantData {
				t.Errorf("resolveConflict = %v, want %v (%v)", got, tc.wantData, out["errors"])
			}
			want := models.Decision{ConflictID: "canonical-x1", ClaimAID: "a", ClaimBID: "b", PreferredClaimID: "a"}
			if rec.recorded == nil || *rec.recorded != want || rec.userID != anonUser {
				t.Errorf("recorded %q %+v, want %+v", rec.userID, rec.recorded, want)
			}
			if resolved := store.resolved != [3]string{}; resolved != tc.wantResolved {
				t.Errorf("neo4j resolve attempted = %v, want %v", resolved, tc.wantResolved)
			}
		})
	}
}
