package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/uigs/ingestion/internal/models"
	"github.com/uigs/ingestion/internal/repository"
	"github.com/uigs/pkg/auth"
	shared "github.com/uigs/pkg/models"
	"github.com/uigs/pkg/redisx"
)

const jwtSecret = "handler-test-secret-handler-test-secret"

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// ---------- fakes ----------

type fakeEvents struct {
	mu     sync.Mutex
	events map[string]models.IngestionEvent
	outbox [][]byte
}

func newFakeEvents() *fakeEvents { return &fakeEvents{events: map[string]models.IngestionEvent{}} }

func (f *fakeEvents) CreateEventWithOutbox(_ context.Context, e *models.IngestionEvent, msg []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events[e.EventID] = *e
	f.outbox = append(f.outbox, msg)
	return nil
}

func (f *fakeEvents) GetEventByID(_ context.Context, userID, id string) (*models.IngestionEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.events[id]
	if !ok || e.UserID != userID {
		return nil, repository.ErrNotFound
	}
	return &e, nil
}

func (f *fakeEvents) GetEventsByUser(_ context.Context, userID string, _ int) ([]models.IngestionEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []models.IngestionEvent
	for _, e := range f.events {
		if e.UserID == userID {
			out = append(out, e)
		}
	}
	return out, nil
}

type countingKicker struct{ n int }

func (k *countingKicker) Kick() { k.n++ }

type token struct {
	user, family string
	revoked      bool
	expires      time.Time
}

type fakeUsers struct {
	mu     sync.Mutex
	users  map[string]*models.User // by id
	tokens map[string]*token       // by hash
}

func newFakeUsers() *fakeUsers {
	return &fakeUsers{users: map[string]*models.User{}, tokens: map[string]*token{}}
}

func (f *fakeUsers) CreateUser(_ context.Context, email, hash, name string) (*models.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range f.users {
		if u.Email == strings.ToLower(email) {
			return nil, repository.ErrEmailTaken
		}
	}
	u := &models.User{ID: "u-" + email, Email: strings.ToLower(email), DisplayName: name, PasswordHash: hash}
	f.users[u.ID] = u
	return u, nil
}

func (f *fakeUsers) UserByEmail(_ context.Context, email string) (*models.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range f.users {
		if u.Email == strings.ToLower(email) {
			return u, nil
		}
	}
	return nil, repository.ErrNotFound
}

func (f *fakeUsers) UserByID(_ context.Context, id string) (*models.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, ok := f.users[id]; ok {
		return u, nil
	}
	return nil, repository.ErrNotFound
}

func (f *fakeUsers) UpsertGoogleUser(context.Context, string, string, bool, string) (*models.User, error) {
	return nil, repository.ErrNotFound
}

func (f *fakeUsers) InsertRefreshToken(_ context.Context, hash, user, family string, exp time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokens[hash] = &token{user: user, family: family, expires: exp}
	return nil
}

func (f *fakeUsers) RotateRefreshToken(_ context.Context, oldHash, newHash string, now, exp time.Time) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.tokens[oldHash]
	if !ok || !t.expires.After(now) {
		return "", repository.ErrNotFound
	}
	if t.revoked {
		for _, other := range f.tokens {
			if other.family == t.family {
				other.revoked = true
			}
		}
		return "", repository.ErrTokenReused
	}
	t.revoked = true
	f.tokens[newHash] = &token{user: t.user, family: t.family, expires: exp}
	return t.user, nil
}

func (f *fakeUsers) RevokeRefreshToken(_ context.Context, hash string, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t, ok := f.tokens[hash]; ok {
		for _, other := range f.tokens {
			if other.family == t.family {
				other.revoked = true
			}
		}
	}
	return nil
}

// ---------- harness ----------

type harness struct {
	router *gin.Engine
	events *fakeEvents
	users  *fakeUsers
	kicker *countingKicker
	tokens *auth.Tokens
}

func newHarness(t *testing.T, perMinute int) *harness {
	t.Helper()
	gin.SetMode(gin.TestMode)
	tokens, err := auth.NewTokens(jwtSecret, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	limiter := redisx.NewRateLimiter(rdb)

	h := &harness{events: newFakeEvents(), users: newFakeUsers(), kicker: &countingKicker{}, tokens: tokens}
	ingest := NewIngestHandler(h.events, h.kicker, limiter, redisx.NewIdempotency(rdb, time.Hour), IngestLimits{PerMinute: perMinute}, quiet())
	authH, err := NewAuthHandler(h.users, tokens, AuthConfig{DemoUserID: "demo-user"}, limiter, quiet())
	if err != nil {
		t.Fatal(err)
	}
	require := auth.Require(tokens, auth.Options{})

	r := gin.New()
	r.POST("/ingest", BodyLimit(1<<20), require, ingest.HandleIngest)
	r.GET("/events/:id", require, ingest.HandleGetEvent)
	r.POST("/auth/register", authH.Register)
	r.POST("/auth/login", authH.Login)
	r.POST("/auth/demo", authH.Demo)
	r.POST("/auth/refresh", authH.Refresh)
	r.POST("/auth/logout", authH.Logout)
	r.GET("/auth/me", require, authH.Me)
	h.router = r
	return h
}

func (h *harness) bearer(t *testing.T, userID string) string {
	t.Helper()
	tok, err := h.tokens.Issue(userID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return "Bearer " + tok
}

func (h *harness) do(method, path, authz string, body any, cookies []*http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if authz != "" {
		req.Header.Set("Authorization", authz)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.router.ServeHTTP(w, req)
	return w
}

func sampleVC() map[string]any {
	return map[string]any{
		"source_type": "VC",
		"payload": map[string]any{
			"@context":          []any{"https://www.w3.org/2018/credentials/v1"},
			"type":              []any{"VerifiableCredential", "UniversityDegreeCredential"},
			"issuer":            "did:example:university",
			"issuanceDate":      "2024-01-15T00:00:00Z",
			"credentialSubject": map[string]any{"name": "John Doe"},
		},
	}
}

func cookie(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// ---------- ingest tests ----------

func TestIngest_StoresEventAndOutboxForTokenUser(t *testing.T) {
	h := newHarness(t, 30)
	w := h.do(http.MethodPost, "/ingest", h.bearer(t, "user-1"), sampleVC(), nil, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d body=%s", w.Code, w.Body)
	}
	var resp models.IngestionResponse
	_ = json.Unmarshal(w.Body.Bytes(), &resp)

	if len(h.events.outbox) != 1 || h.kicker.n != 1 {
		t.Fatalf("outbox rows = %d, kicks = %d; want 1 and 1", len(h.events.outbox), h.kicker.n)
	}
	var msg shared.QueueMessage
	if err := json.Unmarshal(h.events.outbox[0], &msg); err != nil {
		t.Fatal(err)
	}
	if msg.UserID != "user-1" || msg.EventID != resp.EventID || msg.SourceType != shared.SourceTypeVC {
		t.Errorf("queue message = %+v", msg)
	}
}

func TestIngest_Rejections(t *testing.T) {
	h := newHarness(t, 30)
	badVC := sampleVC()
	delete(badVC["payload"].(map[string]any), "issuer")
	googleVC := sampleVC()
	googleVC["payload"].(map[string]any)["issuer"] = map[string]any{"id": "HTTPS://Accounts.Google.com/"}
	oidcTypedVC := sampleVC()
	oidcTypedVC["payload"].(map[string]any)["type"] = []any{"VerifiableCredential", "OIDCCredential"}

	googleNamedVC := sampleVC()
	googleNamedVC["payload"].(map[string]any)["issuer"] = map[string]any{"id": "did:example:x", "name": " Google "}
	badDateVC := sampleVC()
	badDateVC["payload"].(map[string]any)["issuanceDate"] = "yesterday"

	tests := []struct {
		name   string
		authz  string
		body   any
		status int
	}{
		{"vc named after google", h.bearer(t, "u"), googleNamedVC, http.StatusUnprocessableEntity},
		{"unparseable date", h.bearer(t, "u"), badDateVC, http.StatusUnprocessableEntity},
		{"manual source has no consumer", h.bearer(t, "u"), map[string]any{"source_type": "MANUAL", "payload": map[string]any{"a": 1}}, http.StatusUnprocessableEntity},
		{"no token", "", sampleVC(), http.StatusUnauthorized},
		{"oidc cannot be posted directly", h.bearer(t, "u"), map[string]any{"source_type": "OIDC", "payload": map[string]any{"iss": "https://accounts.google.com"}}, http.StatusUnprocessableEntity},
		{"invalid vc", h.bearer(t, "u"), badVC, http.StatusUnprocessableEntity},
		{"vc posing as google sign-in", h.bearer(t, "u"), googleVC, http.StatusUnprocessableEntity},
		{"vc typed as oidc credential", h.bearer(t, "u"), oidcTypedVC, http.StatusUnprocessableEntity},
		{"unknown source type", h.bearer(t, "u"), map[string]any{"source_type": "X", "payload": map[string]any{}}, http.StatusBadRequest},
		{"decisions cannot be posted directly", h.bearer(t, "u"), map[string]any{"source_type": "DECISION", "payload": map[string]any{"conflict_id": "c"}}, http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if w := h.do(http.MethodPost, "/ingest", tc.authz, tc.body, nil, nil); w.Code != tc.status {
				t.Errorf("status = %d, want %d (%s)", w.Code, tc.status, w.Body)
			}
		})
	}
	if len(h.events.outbox) != 0 {
		t.Errorf("rejected requests wrote %d outbox rows", len(h.events.outbox))
	}
}

func TestIngest_BodyLimit(t *testing.T) {
	h := newHarness(t, 30)
	big := sampleVC()
	big["payload"].(map[string]any)["credentialSubject"] = map[string]any{"blob": strings.Repeat("x", 2<<20)}
	if w := h.do(http.MethodPost, "/ingest", h.bearer(t, "u"), big, nil, nil); w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 for a 2 MB body", w.Code)
	}
}

func TestIngest_RateLimited(t *testing.T) {
	h := newHarness(t, 2)
	authz := h.bearer(t, "user-1")
	for i := 0; i < 2; i++ {
		if w := h.do(http.MethodPost, "/ingest", authz, sampleVC(), nil, nil); w.Code != http.StatusCreated {
			t.Fatalf("request %d status = %d", i+1, w.Code)
		}
	}
	w := h.do(http.MethodPost, "/ingest", authz, sampleVC(), nil, nil)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Errorf("3rd request status = %d, Retry-After=%q; want 429 with Retry-After", w.Code, w.Header().Get("Retry-After"))
	}
	if w := h.do(http.MethodPost, "/ingest", h.bearer(t, "user-2"), sampleVC(), nil, nil); w.Code != http.StatusCreated {
		t.Errorf("other user status = %d, want limits per user", w.Code)
	}
}

func TestIngest_IdempotencyKeyReturnsOriginalEvent(t *testing.T) {
	h := newHarness(t, 30)
	authz := h.bearer(t, "user-1")
	key := map[string]string{"Idempotency-Key": "upload-42"}

	first := h.do(http.MethodPost, "/ingest", authz, sampleVC(), nil, key)
	second := h.do(http.MethodPost, "/ingest", authz, sampleVC(), nil, key)
	if first.Code != http.StatusCreated || second.Code != http.StatusOK {
		t.Fatalf("statuses = %d, %d; want 201 then 200", first.Code, second.Code)
	}
	var a, b models.IngestionResponse
	_ = json.Unmarshal(first.Body.Bytes(), &a)
	_ = json.Unmarshal(second.Body.Bytes(), &b)
	if a.EventID != b.EventID || len(h.events.outbox) != 1 {
		t.Errorf("event ids %s vs %s, outbox rows %d; want same id and one row", a.EventID, b.EventID, len(h.events.outbox))
	}

	// Keys are scoped per user: another user's identical key is a new request.
	if w := h.do(http.MethodPost, "/ingest", h.bearer(t, "user-2"), sampleVC(), nil, key); w.Code != http.StatusCreated {
		t.Errorf("other user with same key: status %d, want 201", w.Code)
	}
}

func TestGetEvent_OnlyOwner(t *testing.T) {
	h := newHarness(t, 30)
	w := h.do(http.MethodPost, "/ingest", h.bearer(t, "owner"), sampleVC(), nil, nil)
	var resp models.IngestionResponse
	_ = json.Unmarshal(w.Body.Bytes(), &resp)

	if w := h.do(http.MethodGet, "/events/"+resp.EventID, h.bearer(t, "owner"), nil, nil, nil); w.Code != http.StatusOK {
		t.Errorf("owner status = %d, want 200", w.Code)
	}
	if w := h.do(http.MethodGet, "/events/"+resp.EventID, h.bearer(t, "intruder"), nil, nil, nil); w.Code != http.StatusNotFound {
		t.Errorf("other user status = %d, want 404 (no existence leak)", w.Code)
	}
}

// ---------- auth tests ----------

func TestRegisterLoginMe(t *testing.T) {
	h := newHarness(t, 30)
	creds := map[string]any{"email": "Ana@Example.com", "password": "correct horse battery"}

	w := h.do(http.MethodPost, "/auth/register", "", creds, nil, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("register status = %d %s", w.Code, w.Body)
	}
	access, refresh := cookie(w, auth.AccessCookie), cookie(w, RefreshCookie)
	if access == nil || refresh == nil || !access.HttpOnly || !refresh.HttpOnly || access.SameSite != http.SameSiteLaxMode {
		t.Fatalf("session cookies missing or not httpOnly/Lax: %v %v", access, refresh)
	}

	if w := h.do(http.MethodPost, "/auth/register", "", creds, nil, nil); w.Code != http.StatusConflict {
		t.Errorf("duplicate register = %d, want 409", w.Code)
	}

	bad := map[string]any{"email": "ana@example.com", "password": "wrong password!!"}
	if w := h.do(http.MethodPost, "/auth/login", "", bad, nil, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("wrong password = %d, want 401", w.Code)
	}
	unknown := map[string]any{"email": "nobody@example.com", "password": "whatever123"}
	if w := h.do(http.MethodPost, "/auth/login", "", unknown, nil, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("unknown email = %d, want 401", w.Code)
	}

	w = h.do(http.MethodPost, "/auth/login", "", map[string]any{"email": "ana@example.com", "password": "correct horse battery"}, nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("login = %d", w.Code)
	}
	me := h.do(http.MethodGet, "/auth/me", "", nil, []*http.Cookie{cookie(w, auth.AccessCookie)}, nil)
	if me.Code != http.StatusOK || !strings.Contains(me.Body.String(), "ana@example.com") || strings.Contains(me.Body.String(), "$2a$") {
		t.Errorf("me = %d %s (must not expose the hash)", me.Code, me.Body)
	}
}

func TestRegister_Validation(t *testing.T) {
	h := newHarness(t, 30)
	tests := []struct {
		name string
		body map[string]any
	}{
		{"bad email", map[string]any{"email": "not-an-email", "password": "long enough pw"}},
		{"email with a display name", map[string]any{"email": "Jane <a@b.com>", "password": "long enough pw"}},
		{"short password", map[string]any{"email": "a@b.com", "password": "short"}},
		{"too long for bcrypt", map[string]any{"email": "a@b.com", "password": strings.Repeat("x", 73)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if w := h.do(http.MethodPost, "/auth/register", "", tc.body, nil, nil); w.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", w.Code)
			}
		})
	}
}

func TestRefreshRotationAndReuseDetection(t *testing.T) {
	h := newHarness(t, 30)
	w := h.do(http.MethodPost, "/auth/demo", "", nil, nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("demo = %d", w.Code)
	}
	original := cookie(w, RefreshCookie)

	rotated := h.do(http.MethodPost, "/auth/refresh", "", nil, []*http.Cookie{original}, nil)
	if rotated.Code != http.StatusOK {
		t.Fatalf("refresh = %d", rotated.Code)
	}
	next := cookie(rotated, RefreshCookie)
	if next == nil || next.Value == original.Value {
		t.Fatal("refresh did not rotate the token")
	}

	// Replaying the old token (as a thief would) kills the whole session family...
	if w := h.do(http.MethodPost, "/auth/refresh", "", nil, []*http.Cookie{original}, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("reused token = %d, want 401", w.Code)
	}
	// ...including the legitimate newer token.
	if w := h.do(http.MethodPost, "/auth/refresh", "", nil, []*http.Cookie{next}, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("token after reuse = %d, want 401 (family revoked)", w.Code)
	}
}

func TestLogoutRevokesSession(t *testing.T) {
	h := newHarness(t, 30)
	w := h.do(http.MethodPost, "/auth/demo", "", nil, nil, nil)
	refresh := cookie(w, RefreshCookie)

	out := h.do(http.MethodPost, "/auth/logout", "", nil, []*http.Cookie{refresh}, nil)
	if out.Code != http.StatusNoContent {
		t.Fatalf("logout = %d", out.Code)
	}
	if c := cookie(out, auth.AccessCookie); c == nil || c.MaxAge >= 0 {
		t.Error("logout did not clear the access cookie")
	}
	if w := h.do(http.MethodPost, "/auth/refresh", "", nil, []*http.Cookie{refresh}, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("refresh after logout = %d, want 401", w.Code)
	}
}

func TestLogin_PerEmailLimitSurvivesIPRotation(t *testing.T) {
	h := newHarness(t, 30)
	bad := map[string]any{"email": "Ana@Example.com ", "password": "wrong password!!"}
	for i := range 5 {
		ip := map[string]string{"X-Forwarded-For": fmt.Sprintf("203.0.113.%d", i)}
		if w := h.do(http.MethodPost, "/auth/login", "", bad, nil, ip); w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d, want 401", i+1, w.Code)
		}
	}
	ip := map[string]string{"X-Forwarded-For": "198.51.100.9"}
	if w := h.do(http.MethodPost, "/auth/login", "", bad, nil, ip); w.Code != http.StatusTooManyRequests {
		t.Errorf("6th attempt from a new IP = %d, want 429", w.Code)
	}
}

func TestGetEvents_PayloadIsJSON(t *testing.T) {
	h := newHarness(t, 30)
	authz := h.bearer(t, "u")
	if w := h.do(http.MethodPost, "/ingest", authz, sampleVC(), nil, nil); w.Code != http.StatusCreated {
		t.Fatalf("ingest: %d %s", w.Code, w.Body)
	}
	h.router.GET("/events", auth.Require(h.tokens, auth.Options{}), NewIngestHandler(h.events, h.kicker, nil, nil, IngestLimits{}, quiet()).HandleGetUserEvents)
	w := h.do(http.MethodGet, "/events", authz, nil, nil, nil)
	var body struct {
		Events []struct {
			RawPayload map[string]any `json:"raw_payload"`
		} `json:"events"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body.Events) != 1 {
		t.Fatalf("events = %s (%v)", w.Body, err)
	}
	if body.Events[0].RawPayload["issuer"] != "did:example:university" {
		t.Errorf("raw_payload = %v, want the credential as JSON", body.Events[0].RawPayload)
	}
}
