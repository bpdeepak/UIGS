package handlers

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uigs/ingestion/internal/models"
	"github.com/uigs/pkg/auth"
	shared "github.com/uigs/pkg/models"
)

// Google sign-in had no integration test: the handler discovers Google's endpoints at
// construction and there is no way to point it at a fake. This file stands a provider
// up on a local listener and drives the real handler through it — login, callback,
// session, and the OIDC event that becomes the user's first credential — so the
// state/nonce/PKCE dance and every rejection path are exercised without the network.

const (
	testClientID     = "uigs-test-client"
	testClientSecret = "uigs-test-secret"
	testKeyID        = "test-key-1"
)

// mockProvider is Google's side of the exchange: discovery, keys, and the token endpoint.
type mockProvider struct {
	server *httptest.Server
	key    *rsa.PrivateKey

	mu             sync.Mutex
	nonce          string // minted into the ID token
	subject        string
	email          string
	name           string
	tokenStatus    int  // 0 means 200
	omitIDToken    bool // token response without id_token
	badSignature   bool // sign with a key the provider does not publish
	wrongAudience  bool // aud that is not the client
	expiry         time.Time
	requirePKCE    string // the challenge the token endpoint insists on; empty means any verifier
	seenCode       string
	seenVerifier   string
	tokenCalls     int
	discoveryCalls int
}

func newMockProvider(t *testing.T) *mockProvider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating the signing key: %v", err)
	}
	m := &mockProvider{
		key:     key,
		subject: "google-sub-123",
		email:   "deepak@example.com",
		name:    "Deepak B P",
		expiry:  time.Now().Add(time.Hour),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", m.discovery)
	mux.HandleFunc("/keys", m.jwks)
	mux.HandleFunc("/token", m.token)
	m.server = httptest.NewServer(mux)
	t.Cleanup(m.server.Close)
	return m
}

// The test goroutine writes these fields while the server goroutine reads them, so every
// access goes through the mutex: a green run without -race would otherwise be luck.
func (m *mockProvider) setNonce(nonce string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nonce = nonce
}

func (m *mockProvider) setTokenStatus(status int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tokenStatus = status
}

func (m *mockProvider) setOmitIDToken(omit bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.omitIDToken = omit
}

func (m *mockProvider) setBadSignature(bad bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.badSignature = bad
}

func (m *mockProvider) setWrongAudience(wrong bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.wrongAudience = wrong
}

func (m *mockProvider) setExpiry(at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expiry = at
}

func (m *mockProvider) setRequirePKCE(challenge string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requirePKCE = challenge
}

func (m *mockProvider) seen() (code, verifier string, tokenCalls int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.seenCode, m.seenVerifier, m.tokenCalls
}

func (m *mockProvider) discovery(w http.ResponseWriter, _ *http.Request) {
	m.mu.Lock()
	m.discoveryCalls++
	m.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                m.server.URL,
		"authorization_endpoint":                m.server.URL + "/auth",
		"token_endpoint":                        m.server.URL + "/token",
		"jwks_uri":                              m.server.URL + "/keys",
		"id_token_signing_alg_values_supported": []string{"RS256"},
	})
}

func (m *mockProvider) jwks(w http.ResponseWriter, _ *http.Request) {
	pub := m.key.Public().(*rsa.PublicKey)
	writeJSON(w, http.StatusOK, map[string]any{
		"keys": []map[string]any{{
			"kty": "RSA", "kid": testKeyID, "use": "sig", "alg": "RS256",
			"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString([]byte{1, 0, 1}),
		}},
	})
}

func (m *mockProvider) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	m.mu.Lock()
	m.tokenCalls++
	m.seenCode = r.PostForm.Get("code")
	m.seenVerifier = r.PostForm.Get("code_verifier")
	status := m.tokenStatus
	omit := m.omitIDToken
	require := m.requirePKCE
	m.mu.Unlock()

	if status != 0 {
		writeJSON(w, status, map[string]any{"error": "invalid_grant"})
		return
	}
	if r.PostForm.Get("client_id") != testClientID || r.PostForm.Get("client_secret") != testClientSecret {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid_client"})
		return
	}
	if require != "" {
		sum := sha256.Sum256([]byte(m.seenVerifier))
		if base64.RawURLEncoding.EncodeToString(sum[:]) != require {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant", "error_description": "PKCE verification failed"})
			return
		}
	}
	body := map[string]any{"access_token": "access-token", "token_type": "Bearer", "expires_in": 3600}
	if !omit {
		body["id_token"] = m.signIDToken()
	}
	writeJSON(w, http.StatusOK, body)
}

func (m *mockProvider) signIDToken() string {
	m.mu.Lock()
	nonce, subject, email, name := m.nonce, m.subject, m.email, m.name
	badSignature, wrongAudience, expiry := m.badSignature, m.wrongAudience, m.expiry
	m.mu.Unlock()

	audience := testClientID
	if wrongAudience {
		audience = "some-other-client"
	}
	claims := map[string]any{
		"iss": m.server.URL, "aud": audience, "sub": subject,
		"email": email, "email_verified": true, "name": name,
		"given_name": "Deepak", "family_name": "B P", "picture": "https://example.com/p.png",
		"iat": time.Now().Add(-time.Minute).Unix(), "exp": expiry.Unix(),
	}
	if nonce != "" {
		claims["nonce"] = nonce
	}
	header := map[string]any{"alg": "RS256", "kid": testKeyID, "typ": "JWT"}
	headerJSON, _ := json.Marshal(header)
	claimsJSON, _ := json.Marshal(claims)
	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)

	signer := m.key
	if badSignature {
		other, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		signer = other
	}
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, signer, crypto.SHA256, digest[:])
	if err != nil {
		panic(err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// googleUsers lets the OIDC path create its user; the shared fake refuses to, so that a
// password test cannot pass by accident through the Google upsert.
type googleUsers struct {
	*fakeUsers
	mu      sync.Mutex
	bySub   map[string]*models.User
	created int
}

func newGoogleUsers() *googleUsers {
	return &googleUsers{fakeUsers: newFakeUsers(), bySub: map[string]*models.User{}}
}

func (g *googleUsers) UpsertGoogleUser(_ context.Context, sub, email string, _ bool, name string) (*models.User, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if user, ok := g.bySub[sub]; ok {
		return user, nil
	}
	user := &models.User{ID: "google-" + sub, Email: strings.ToLower(email), DisplayName: name}
	g.bySub[sub] = user
	g.created++
	return user, nil
}

// oidcHarness wires the real handler to the fake provider.
type oidcHarness struct {
	provider *mockProvider
	handler  *OIDCHandler
	users    *googleUsers
	events   *fakeEvents
	tokens   *auth.Tokens
	router   *gin.Engine
}

func newOIDCHarness(t *testing.T) *oidcHarness {
	t.Helper()
	return newOIDCHarnessWith(t, OIDCConfig{
		ClientID:     testClientID,
		ClientSecret: testClientSecret,
		RedirectURL:  "https://app.example/auth/oidc/google/callback",
		FrontendURL:  "https://app.example",
	})
}

// newOIDCHarnessWith is the harness with a config a test can bend: the issuer is always
// the fake, since that is what makes the handler reachable offline, and everything else
// is the caller's, so the constructor's own choices can be observed.
func newOIDCHarnessWith(t *testing.T, cfg OIDCConfig) *oidcHarness {
	t.Helper()
	gin.SetMode(gin.TestMode)
	provider := newMockProvider(t)
	ctx := context.Background()

	users := newGoogleUsers()
	events := newFakeEvents()
	kicker := &countingKicker{}
	tokens, err := auth.NewTokens(jwtSecret, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := NewAuthHandler(users, tokens, AuthConfig{DemoUserID: "demo-user"}, nil, quiet())
	if err != nil {
		t.Fatal(err)
	}
	ingest := NewIngestHandler(events, kicker, nil, nil, IngestLimits{}, quiet())

	// The real constructor, with the issuer pointed at the fake: the audience, the scopes,
	// the redirect URL, the secure flag and the verifier are then the ones production
	// builds, not ones the test chose.
	cfg.Issuer = provider.server.URL
	handler, err := NewOIDCHandler(ctx, cfg, users, sessions, ingest, quiet())
	if err != nil {
		t.Fatalf("building the handler: %v", err)
	}

	router := gin.New()
	router.GET("/auth/oidc/google/login", handler.Login)
	router.GET("/auth/oidc/google/callback", handler.Callback)
	return &oidcHarness{provider: provider, handler: handler, users: users, events: events, tokens: tokens, router: router}
}

// login runs the first half of the flow and returns the redirect and the state cookie.
func (h *oidcHarness) login(t *testing.T) (*httptest.ResponseRecorder, *http.Cookie, url.Values) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/oidc/google/login", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("login status = %d, want 302", rec.Code)
	}
	var stateCookie *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == oidcCookie {
			stateCookie = cookie
		}
	}
	if stateCookie == nil {
		t.Fatal("login did not set the oidc state cookie")
	}
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parsing the authorization redirect: %v", err)
	}
	return rec, stateCookie, location.Query()
}

// callback runs the second half with the state cookie from login.
func (h *oidcHarness) callback(t *testing.T, cookie *http.Cookie, query url.Values) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/auth/oidc/google/callback?"+query.Encode(), nil)
	if cookie != nil {
		request.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.router.ServeHTTP(rec, request)
	return rec
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parsing the redirect: %v", err)
	}
	return location.Query().Get("error")
}

func TestGoogleSignIn_LoginAsksGoogleForTheRightThings(t *testing.T) {
	h := newOIDCHarness(t)
	_, cookie, query := h.login(t)

	if got := query.Get("client_id"); got != testClientID {
		t.Errorf("client_id = %q, want %q", got, testClientID)
	}
	if got := query.Get("redirect_uri"); got != "https://app.example/auth/oidc/google/callback" {
		t.Errorf("redirect_uri = %q", got)
	}
	if got := query.Get("response_type"); got != "code" {
		t.Errorf("response_type = %q, want code", got)
	}
	// profile is not optional decoration: the graph's name claims come from it, and a
	// scope list that quietly dropped it would still pass an openid-and-email check.
	for _, want := range []string{"openid", "email", "profile"} {
		if !strings.Contains(query.Get("scope"), want) {
			t.Errorf("scope = %q, want %s in it", query.Get("scope"), want)
		}
	}
	if query.Get("state") == "" || query.Get("nonce") == "" {
		t.Error("state and nonce must both be sent")
	}
	if got := query.Get("code_challenge_method"); got != "S256" {
		t.Errorf("code_challenge_method = %q, want S256", got)
	}
	if query.Get("code_challenge") == "" {
		t.Error("a PKCE challenge is required")
	}
	parts := strings.Split(cookie.Value, ".")
	if len(parts) != 3 {
		t.Fatalf("the state cookie holds %d parts, want state.nonce.verifier", len(parts))
	}
	if parts[0] != query.Get("state") || parts[1] != query.Get("nonce") {
		t.Error("the cookie does not carry the state and nonce that were sent to Google")
	}
	if !cookie.HttpOnly {
		t.Error("the state cookie must be HttpOnly")
	}
	if cookie.SameSite != http.SameSiteLaxMode {
		t.Errorf("SameSite = %v, want Lax so the callback's top-level redirect carries it", cookie.SameSite)
	}
}

// The state cookie's Secure flag has to follow the config, in both directions. Forcing
// it on breaks the local stack, which serves plain HTTP; forcing it off in production
// puts the nonce and the PKCE verifier on the wire in clear, which is the direction that
// fails silently. The harness runs both so neither can happen quietly.
func TestGoogleSignIn_StateCookieSecureFollowsTheConfig(t *testing.T) {
	for _, secure := range []bool{false, true} {
		h := newOIDCHarnessWith(t, OIDCConfig{
			ClientID:     testClientID,
			ClientSecret: testClientSecret,
			RedirectURL:  "https://app.example/auth/oidc/google/callback",
			FrontendURL:  "https://app.example",
			SecureCookie: secure,
		})
		_, cookie, _ := h.login(t)
		if cookie.Secure != secure {
			t.Errorf("SecureCookie=%v: the state cookie has Secure=%v", secure, cookie.Secure)
		}
	}
}

func TestGoogleSignIn_CompletesTheSignInAndRecordsTheIdentity(t *testing.T) {
	h := newOIDCHarness(t)
	_, cookie, query := h.login(t)
	h.provider.setNonce(strings.Split(cookie.Value, ".")[1])

	rec := h.callback(t, cookie, url.Values{"state": {query.Get("state")}, "code": {"auth-code-1"}})

	if rec.Code != http.StatusFound {
		t.Fatalf("callback status = %d, want 302", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "https://app.example/dashboard" {
		t.Fatalf("redirected to %q, want the dashboard", got)
	}

	names := map[string]bool{}
	for _, c := range rec.Result().Cookies() {
		names[c.Name] = true
	}
	if !names[RefreshCookie] || !names[auth.AccessCookie] {
		t.Errorf("session cookies missing: got %v", names)
	}

	// The browser is signed in as the same user, not only the refresh-token row: the
	// access cookie is a token this server issued, and its subject has to be the account
	// Google asserted. A session opened for the wrong user would otherwise pass.
	var accessCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.AccessCookie {
			accessCookie = c
		}
	}
	if accessCookie == nil {
		t.Fatal("no access cookie was set, so the browser was not signed in")
	}
	claims, err := h.tokens.Verify(accessCookie.Value, time.Now())
	if err != nil {
		t.Fatalf("the access cookie is not a token this server issued: %v", err)
	}
	if claims.Subject != "google-google-sub-123" {
		t.Errorf("the access cookie names %q, want the user Google asserted", claims.Subject)
	}

	if h.users.created != 1 {
		t.Errorf("created %d users, want 1", h.users.created)
	}

	// The verified Google identity is recorded as an OIDC event, which is what puts the
	// Google claims into the user's graph.
	h.events.mu.Lock()
	defer h.events.mu.Unlock()
	if len(h.events.events) != 1 {
		t.Fatalf("recorded %d events, want 1", len(h.events.events))
	}
	for _, event := range h.events.events {
		if event.SourceType != shared.SourceTypeOIDC {
			t.Errorf("source type = %q, want OIDC", event.SourceType)
		}
		var payload map[string]any
		if err := json.Unmarshal(event.RawPayload, &payload); err != nil {
			t.Fatalf("decoding the recorded payload: %v", err)
		}
		if payload["sub"] != "google-sub-123" || payload["email"] != "deepak@example.com" {
			t.Errorf("recorded payload = %v, want the Google subject and email", payload)
		}
		if payload["iss"] != h.provider.server.URL {
			t.Errorf("recorded issuer = %v, want the provider", payload["iss"])
		}
		// The identity has to land in the account Google asserted, not in some other one.
		if event.UserID != "google-google-sub-123" {
			t.Errorf("the OIDC event was recorded for %q, want the user created from the Google subject", event.UserID)
		}
	}

	// The session must be that user's too: a refresh token row names its owner.
	h.users.fakeUsers.mu.Lock()
	defer h.users.fakeUsers.mu.Unlock()
	if len(h.users.fakeUsers.tokens) == 0 {
		t.Fatal("no refresh token was stored, so no session was opened")
	}
	for hash, row := range h.users.fakeUsers.tokens {
		if row.user != "google-google-sub-123" {
			t.Errorf("refresh token %q belongs to %q, want the Google user", hash, row.user)
		}
	}
}

func TestNewOIDCHandler_RefusesAnIncompleteConfig(t *testing.T) {
	users := newGoogleUsers()
	tokens, err := auth.NewTokens(jwtSecret, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := NewAuthHandler(users, tokens, AuthConfig{DemoUserID: "demo-user"}, nil, quiet())
	if err != nil {
		t.Fatal(err)
	}
	ingest := NewIngestHandler(newFakeEvents(), &countingKicker{}, nil, nil, IngestLimits{}, quiet())
	full := OIDCConfig{ClientID: testClientID, ClientSecret: testClientSecret, RedirectURL: "https://app.example/cb"}

	for _, tc := range []struct {
		name string
		cfg  OIDCConfig
	}{
		{name: "no client id", cfg: OIDCConfig{ClientSecret: full.ClientSecret, RedirectURL: full.RedirectURL}},
		{name: "no client secret", cfg: OIDCConfig{ClientID: full.ClientID, RedirectURL: full.RedirectURL}},
		{name: "no redirect url", cfg: OIDCConfig{ClientID: full.ClientID, ClientSecret: full.ClientSecret}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewOIDCHandler(context.Background(), tc.cfg, users, sessions, ingest, quiet()); err == nil {
				t.Fatal("an incomplete config was accepted, so Google sign-in would start half-configured")
			}
		})
	}
}

func TestGoogleSignIn_SendsThePKCEVerifierItPromised(t *testing.T) {
	h := newOIDCHarness(t)
	_, cookie, query := h.login(t)
	h.provider.setNonce(strings.Split(cookie.Value, ".")[1])
	// The token endpoint now checks the verifier against the challenge from the redirect.
	h.provider.setRequirePKCE(query.Get("code_challenge"))

	rec := h.callback(t, cookie, url.Values{"state": {query.Get("state")}, "code": {"auth-code-1"}})

	if got := rec.Header().Get("Location"); got != "https://app.example/dashboard" {
		t.Fatalf("redirected to %q; the verifier did not match the challenge", got)
	}
	code, verifier, _ := h.provider.seen()
	if code != "auth-code-1" {
		t.Errorf("token endpoint saw code %q", code)
	}
	if verifier == "" {
		t.Error("no code_verifier reached the token endpoint")
	}
}

func TestGoogleSignIn_RejectsAMismatchedState(t *testing.T) {
	h := newOIDCHarness(t)
	_, cookie, _ := h.login(t)

	rec := h.callback(t, cookie, url.Values{"state": {"not-the-state"}, "code": {"auth-code-1"}})

	if code := errorCode(t, rec); code != "invalid_state" {
		t.Fatalf("error = %q, want invalid_state", code)
	}
	if _, _, calls := h.provider.seen(); calls != 0 {
		t.Error("a mismatched state must not reach the token endpoint")
	}
}

func TestGoogleSignIn_RejectsACallbackWithNoStateCookie(t *testing.T) {
	h := newOIDCHarness(t)

	rec := h.callback(t, nil, url.Values{"state": {"anything"}, "code": {"auth-code-1"}})

	if code := errorCode(t, rec); code != "invalid_state" {
		t.Fatalf("error = %q, want invalid_state", code)
	}
}

func TestGoogleSignIn_ReportsAGoogleSideError(t *testing.T) {
	h := newOIDCHarness(t)

	rec := h.callback(t, &http.Cookie{Name: oidcCookie, Value: "a.b.c"}, url.Values{"error": {"access_denied"}})

	if code := errorCode(t, rec); code != "google_access_denied" {
		t.Fatalf("error = %q, want google_access_denied", code)
	}
}

func TestGoogleSignIn_FailsWhenTheExchangeFails(t *testing.T) {
	h := newOIDCHarness(t)
	_, cookie, query := h.login(t)
	h.provider.setTokenStatus(http.StatusBadRequest)

	rec := h.callback(t, cookie, url.Values{"state": {query.Get("state")}, "code": {"auth-code-1"}})

	if code := errorCode(t, rec); code != "exchange_failed" {
		t.Fatalf("error = %q, want exchange_failed", code)
	}
}

func TestGoogleSignIn_FailsWithoutAnIDToken(t *testing.T) {
	h := newOIDCHarness(t)
	_, cookie, query := h.login(t)
	h.provider.setOmitIDToken(true)

	rec := h.callback(t, cookie, url.Values{"state": {query.Get("state")}, "code": {"auth-code-1"}})

	if code := errorCode(t, rec); code != "no_id_token" {
		t.Fatalf("error = %q, want no_id_token", code)
	}
}

// The three invalid_id_token cases below (another signing key, another audience, an
// expired token) only mean something next to the passing control above: the completed
// sign-in is what proves this harness says yes to a sound token, so a rejection here is
// the verifier refusing the token rather than the harness failing for its own reasons.

func TestGoogleSignIn_RejectsATokenSignedByAnotherKey(t *testing.T) {
	h := newOIDCHarness(t)
	_, cookie, query := h.login(t)
	h.provider.setNonce(strings.Split(cookie.Value, ".")[1])
	h.provider.setBadSignature(true)

	rec := h.callback(t, cookie, url.Values{"state": {query.Get("state")}, "code": {"auth-code-1"}})

	if code := errorCode(t, rec); code != "invalid_id_token" {
		t.Fatalf("error = %q, want invalid_id_token", code)
	}
}

func TestGoogleSignIn_RejectsATokenForAnotherAudience(t *testing.T) {
	h := newOIDCHarness(t)
	_, cookie, query := h.login(t)
	h.provider.setNonce(strings.Split(cookie.Value, ".")[1])
	h.provider.setWrongAudience(true)

	rec := h.callback(t, cookie, url.Values{"state": {query.Get("state")}, "code": {"auth-code-1"}})

	if code := errorCode(t, rec); code != "invalid_id_token" {
		t.Fatalf("error = %q, want invalid_id_token", code)
	}
}

func TestGoogleSignIn_RejectsAnExpiredToken(t *testing.T) {
	h := newOIDCHarness(t)
	_, cookie, query := h.login(t)
	h.provider.setNonce(strings.Split(cookie.Value, ".")[1])
	h.provider.setExpiry(time.Now().Add(-time.Minute))

	rec := h.callback(t, cookie, url.Values{"state": {query.Get("state")}, "code": {"auth-code-1"}})

	if code := errorCode(t, rec); code != "invalid_id_token" {
		t.Fatalf("error = %q, want invalid_id_token", code)
	}
}

func TestGoogleSignIn_RejectsATokenForAnotherNonce(t *testing.T) {
	h := newOIDCHarness(t)
	_, cookie, query := h.login(t)
	h.provider.setNonce("a-nonce-from-another-session")

	rec := h.callback(t, cookie, url.Values{"state": {query.Get("state")}, "code": {"auth-code-1"}})

	if code := errorCode(t, rec); code != "invalid_nonce" {
		t.Fatalf("error = %q, want invalid_nonce", code)
	}
	if h.users.created != 0 {
		t.Error("a rejected token must not create a user")
	}
}

func TestGoogleSignIn_ClearsTheStateCookieOnEveryCallback(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state string
	}{
		{name: "after a completed sign-in"},
		{name: "after a rejected one", state: "not-the-state"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newOIDCHarness(t)
			_, cookie, query := h.login(t)
			h.provider.setNonce(strings.Split(cookie.Value, ".")[1])
			state := query.Get("state")
			if tc.state != "" {
				state = tc.state
			}

			rec := h.callback(t, cookie, url.Values{"state": {state}, "code": {"auth-code-1"}})

			// The cookie must be there and must be expired: a callback that silently sends
			// no cookie at all would leave a stale state cookie in the browser.
			var cleared *http.Cookie
			for _, c := range rec.Result().Cookies() {
				if c.Name == oidcCookie {
					cleared = c
				}
			}
			if cleared == nil {
				t.Fatal("the callback did not set the state cookie at all, so nothing was cleared")
			}
			if cleared.MaxAge >= 0 || cleared.Value != "" {
				t.Fatalf("the state cookie was not cleared: %+v", cleared)
			}
		})
	}
}
