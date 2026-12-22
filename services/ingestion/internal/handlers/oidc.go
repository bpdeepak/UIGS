package handlers

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gin-gonic/gin"
	shared "github.com/uigs/pkg/models"
	"golang.org/x/oauth2"
)

const (
	googleIssuer = "https://accounts.google.com"
	oidcCookie   = "uigs_oidc"
)

// OIDCConfig configures Google sign-in. RedirectURL must be the public callback
// URL (through the frontend's rewrite in production, so cookies stay first-party).
type OIDCConfig struct {
	ClientID     string
	ClientSecret string
	RedirectURL  string
	FrontendURL  string
	SecureCookie bool
	// Issuer is the OIDC issuer whose endpoints are discovered. Empty means Google.
	// Nothing in production sets it; the tests point it at a local provider so the
	// constructor — audience, scopes, redirect URL and the secure-cookie flag — is
	// exercised instead of a hand-built handler.
	Issuer string
}

// OIDCHandler implements "Sign in with Google" (authorization code + PKCE).
type OIDCHandler struct {
	oauth       oauth2.Config
	verifier    *oidc.IDTokenVerifier
	users       UserStore
	sessions    *AuthHandler
	ingest      *IngestHandler
	frontendURL string
	secure      bool
	logger      *slog.Logger
}

// NewOIDCHandler discovers Google's endpoints. Callers treat an error as
// "Google sign-in disabled" rather than a fatal startup error.
func NewOIDCHandler(ctx context.Context, cfg OIDCConfig, users UserStore, sessions *AuthHandler, ingest *IngestHandler, logger *slog.Logger) (*OIDCHandler, error) {
	if cfg.ClientID == "" || cfg.ClientSecret == "" || cfg.RedirectURL == "" {
		return nil, errors.New("GOOGLE_CLIENT_ID, GOOGLE_CLIENT_SECRET and GOOGLE_REDIRECT_URL are required")
	}
	issuer := cfg.Issuer
	if issuer == "" {
		issuer = googleIssuer
	}
	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, fmt.Errorf("discovering OIDC endpoints for %s: %w", issuer, err)
	}
	return &OIDCHandler{
		oauth: oauth2.Config{
			ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, RedirectURL: cfg.RedirectURL,
			Endpoint: provider.Endpoint(), Scopes: []string{oidc.ScopeOpenID, "email", "profile"},
		},
		verifier:    provider.Verifier(&oidc.Config{ClientID: cfg.ClientID}),
		users:       users,
		sessions:    sessions,
		ingest:      ingest,
		frontendURL: strings.TrimRight(cfg.FrontendURL, "/"),
		secure:      cfg.SecureCookie,
		logger:      logger,
	}, nil
}

// Login redirects to Google.
// GET /auth/oidc/google/login
func (h *OIDCHandler) Login(c *gin.Context) {
	state, err1 := randomString()
	nonce, err2 := randomString()
	if err := errors.Join(err1, err2); err != nil {
		h.redirectError(c, "internal_error", err)
		return
	}
	verifier := oauth2.GenerateVerifier()

	// SameSite=Lax is required: the callback is a top-level redirect from Google,
	// and Lax cookies are sent on top-level GET navigations.
	http.SetCookie(c.Writer, &http.Cookie{
		Name: oidcCookie, Value: state + "." + nonce + "." + verifier, Path: "/", MaxAge: 600,
		HttpOnly: true, Secure: h.secure, SameSite: http.SameSiteLaxMode,
	})
	c.Redirect(http.StatusFound, h.oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)))
}

// Callback finishes sign-in, starts a session and records the Google identity as an OIDC event.
// GET /auth/oidc/google/callback
func (h *OIDCHandler) Callback(c *gin.Context) {
	ctx := c.Request.Context()
	cookie, _ := c.Cookie(oidcCookie)
	http.SetCookie(c.Writer, &http.Cookie{Name: oidcCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: h.secure, SameSite: http.SameSiteLaxMode})

	if e := c.Query("error"); e != "" {
		h.redirectError(c, "google_"+e, nil)
		return
	}
	parts := strings.SplitN(cookie, ".", 3)
	if len(parts) != 3 || subtle.ConstantTimeCompare([]byte(parts[0]), []byte(c.Query("state"))) != 1 {
		h.redirectError(c, "invalid_state", nil)
		return
	}
	nonce, verifier := parts[1], parts[2]

	token, err := h.oauth.Exchange(ctx, c.Query("code"), oauth2.VerifierOption(verifier))
	if err != nil {
		h.redirectError(c, "exchange_failed", err)
		return
	}
	rawID, ok := token.Extra("id_token").(string)
	if !ok {
		h.redirectError(c, "no_id_token", nil)
		return
	}
	idToken, err := h.verifier.Verify(ctx, rawID) // checks signature, issuer, audience, expiry
	if err != nil {
		h.redirectError(c, "invalid_id_token", err)
		return
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(nonce)) != 1 {
		h.redirectError(c, "invalid_nonce", nil)
		return
	}

	var claims struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
		GivenName     string `json:"given_name"`
		FamilyName    string `json:"family_name"`
		Picture       string `json:"picture"`
	}
	if err := idToken.Claims(&claims); err != nil {
		h.redirectError(c, "invalid_claims", err)
		return
	}

	user, err := h.users.UpsertGoogleUser(ctx, idToken.Subject, claims.Email, claims.EmailVerified, claims.Name)
	if err != nil {
		h.redirectError(c, "account_error", err)
		return
	}
	if err := h.sessions.StartSession(c, user.ID); err != nil {
		h.redirectError(c, "session_error", err)
		return
	}
	if _, err := h.sessions.SetAccessCookie(c, user.ID); err != nil {
		h.redirectError(c, "session_error", err)
		return
	}

	// The verified Google identity becomes a fragment in the user's graph.
	payload := map[string]any{
		"iss": idToken.Issuer, "sub": idToken.Subject, "email": claims.Email,
		"email_verified": claims.EmailVerified, "name": claims.Name,
		"given_name": claims.GivenName, "family_name": claims.FamilyName, "picture": claims.Picture,
	}
	if _, err := h.ingest.Ingest(ctx, user.ID, shared.SourceTypeOIDC, payload); err != nil {
		// Sign-in still succeeds; the identity can be re-added by signing in again.
		h.logger.Error("recording OIDC identity", "error", err, "user_id", user.ID)
	}
	c.Redirect(http.StatusFound, h.frontendURL+"/dashboard")
}

func (h *OIDCHandler) redirectError(c *gin.Context, code string, err error) {
	if err != nil {
		h.logger.Warn("google sign-in failed", "code", code, "error", err)
	}
	c.Redirect(http.StatusFound, h.frontendURL+"/login?error="+url.QueryEscape(code))
}

func randomString() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
