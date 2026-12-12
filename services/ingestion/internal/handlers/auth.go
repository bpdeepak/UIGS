package handlers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/uigs/ingestion/internal/models"
	"github.com/uigs/ingestion/internal/repository"
	"github.com/uigs/pkg/auth"
	"golang.org/x/crypto/bcrypt"
)

// RefreshCookie carries the opaque refresh token.
const RefreshCookie = "uigs_refresh"

const (
	bcryptCost     = 12
	minPasswordLen = 10
	maxPasswordLen = 72 // bcrypt ignores bytes beyond 72
)

// UserStore is the storage the auth handlers need.
type UserStore interface {
	CreateUser(ctx context.Context, email, passwordHash, displayName string) (*models.User, error)
	UserByEmail(ctx context.Context, email string) (*models.User, error)
	UserByID(ctx context.Context, id string) (*models.User, error)
	UpsertGoogleUser(ctx context.Context, sub, email string, emailVerified bool, name string) (*models.User, error)
	InsertRefreshToken(ctx context.Context, hash, userID, familyID string, expiresAt time.Time) error
	RotateRefreshToken(ctx context.Context, oldHash, newHash string, now, newExpiry time.Time) (string, error)
	RevokeRefreshToken(ctx context.Context, hash string, now time.Time) error
}

// CookieConfig controls session cookies. Secure must be true outside localhost.
type CookieConfig struct {
	Secure bool
}

// AuthConfig configures the auth handlers.
type AuthConfig struct {
	RefreshTTL time.Duration
	Cookies    CookieConfig
	DemoUserID string // empty disables POST /auth/demo
}

// AuthHandler serves the session endpoints.
type AuthHandler struct {
	users   UserStore
	tokens  *auth.Tokens
	cfg     AuthConfig
	limiter Limiter
	logger  *slog.Logger
	now     func() time.Time
	// dummyHash keeps login timing equal whether or not the email exists.
	dummyHash []byte
}

// NewAuthHandler wires the auth handlers. limiter may be nil.
func NewAuthHandler(users UserStore, tokens *auth.Tokens, cfg AuthConfig, limiter Limiter, logger *slog.Logger) (*AuthHandler, error) {
	if cfg.RefreshTTL <= 0 {
		cfg.RefreshTTL = 30 * 24 * time.Hour
	}
	dummy, err := bcrypt.GenerateFromPassword([]byte("timing-equaliser-not-a-password"), bcryptCost)
	if err != nil {
		return nil, err
	}
	return &AuthHandler{users: users, tokens: tokens, cfg: cfg, limiter: limiter, logger: logger, now: time.Now, dummyHash: dummy}, nil
}

type credentialsRequest struct {
	Email       string `json:"email" binding:"required"`
	Password    string `json:"password" binding:"required"`
	DisplayName string `json:"display_name"`
}

type sessionResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
	UserID      string `json:"user_id"`
}

// Register creates a password account and signs it in.
// POST /api/v1/auth/register
func (h *AuthHandler) Register(c *gin.Context) {
	if !allow(c, h.limiter, h.logger, "register:"+c.ClientIP(), 5) {
		return
	}
	var req credentialsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errorJSON(c, http.StatusBadRequest, "invalid_request", "email and password are required")
		return
	}
	// ParseAddress also accepts "Name <a@b.com>", which must not be stored as an email.
	if addr, err := mail.ParseAddress(req.Email); err != nil || addr.Address != strings.TrimSpace(req.Email) {
		errorJSON(c, http.StatusBadRequest, "invalid_email", "Enter a valid email address")
		return
	}
	if n := len(req.Password); n < minPasswordLen || n > maxPasswordLen {
		errorJSON(c, http.StatusBadRequest, "weak_password", "Password must be 10 to 72 characters")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcryptCost)
	if err != nil {
		h.fail(c, "hashing password", err)
		return
	}
	user, err := h.users.CreateUser(c.Request.Context(), req.Email, string(hash), req.DisplayName)
	if errors.Is(err, repository.ErrEmailTaken) {
		errorJSON(c, http.StatusConflict, "email_taken", "An account with this email already exists")
		return
	}
	if err != nil {
		h.fail(c, "creating user", err)
		return
	}
	h.startSession(c, http.StatusCreated, user.ID)
}

// Login signs in with email and password.
// POST /api/v1/auth/login
func (h *AuthHandler) Login(c *gin.Context) {
	if !allow(c, h.limiter, h.logger, "login:"+c.ClientIP(), 10) {
		return
	}
	var req credentialsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errorJSON(c, http.StatusBadRequest, "invalid_request", "email and password are required")
		return
	}
	// Per-account limit stops password guessing spread across many IPs.
	if !allow(c, h.limiter, h.logger, "login-email:"+strings.ToLower(strings.TrimSpace(req.Email)), 5) {
		return
	}
	user, err := h.users.UserByEmail(c.Request.Context(), req.Email)
	if err != nil && !errors.Is(err, repository.ErrNotFound) {
		h.fail(c, "loading user", err)
		return
	}
	hash := h.dummyHash
	if user != nil && user.PasswordHash != "" {
		hash = []byte(user.PasswordHash)
	}
	// Always run bcrypt so response time doesn't reveal whether the email exists.
	pwErr := bcrypt.CompareHashAndPassword(hash, []byte(req.Password))
	if user == nil || user.PasswordHash == "" || pwErr != nil {
		errorJSON(c, http.StatusUnauthorized, "invalid_credentials", "Email or password is incorrect")
		return
	}
	h.startSession(c, http.StatusOK, user.ID)
}

// Demo signs in as the shared demo account.
// POST /api/v1/auth/demo
func (h *AuthHandler) Demo(c *gin.Context) {
	if h.cfg.DemoUserID == "" {
		errorJSON(c, http.StatusNotFound, "not_found", "Demo is disabled")
		return
	}
	if !allow(c, h.limiter, h.logger, "demo:"+c.ClientIP(), 10) {
		return
	}
	h.startSession(c, http.StatusOK, h.cfg.DemoUserID)
}

// Providers tells the sign-in page which optional methods this deployment offers.
// GET /api/v1/auth/providers
func (h *AuthHandler) Providers(google bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"google": google, "demo": h.cfg.DemoUserID != ""})
	}
}

// Refresh exchanges a refresh token for a new access + refresh pair.
// POST /api/v1/auth/refresh
func (h *AuthHandler) Refresh(c *gin.Context) {
	raw, err := c.Cookie(RefreshCookie)
	if err != nil || raw == "" {
		errorJSON(c, http.StatusUnauthorized, "unauthorized", "No session")
		return
	}
	now := h.now()
	newRaw, newHash, err := newRefreshToken()
	if err != nil {
		h.fail(c, "generating refresh token", err)
		return
	}
	userID, err := h.users.RotateRefreshToken(c.Request.Context(), hashToken(raw), newHash, now, now.Add(h.cfg.RefreshTTL))
	switch {
	case errors.Is(err, repository.ErrTokenReused):
		h.logger.Warn("refresh token reuse detected; session family revoked", "ip", c.ClientIP())
		h.clearCookies(c)
		errorJSON(c, http.StatusUnauthorized, "session_revoked", "Session ended, please sign in again")
		return
	case errors.Is(err, repository.ErrNotFound):
		h.clearCookies(c)
		errorJSON(c, http.StatusUnauthorized, "unauthorized", "Session expired")
		return
	case err != nil:
		h.fail(c, "rotating refresh token", err)
		return
	}
	h.writeSession(c, http.StatusOK, userID, newRaw)
}

// Logout revokes the session and clears cookies.
// POST /api/v1/auth/logout
func (h *AuthHandler) Logout(c *gin.Context) {
	if raw, err := c.Cookie(RefreshCookie); err == nil && raw != "" {
		if err := h.users.RevokeRefreshToken(c.Request.Context(), hashToken(raw), h.now()); err != nil {
			h.logger.Error("revoking refresh token", "error", err)
		}
	}
	h.clearCookies(c)
	c.Status(http.StatusNoContent)
}

// Me returns the signed-in user.
// GET /api/v1/auth/me
func (h *AuthHandler) Me(c *gin.Context) {
	user, err := h.users.UserByID(c.Request.Context(), c.GetString("user_id"))
	if errors.Is(err, repository.ErrNotFound) {
		errorJSON(c, http.StatusUnauthorized, "unauthorized", "Account no longer exists")
		return
	}
	if err != nil {
		h.fail(c, "loading user", err)
		return
	}
	c.JSON(http.StatusOK, user)
}

// startSession creates a new refresh-token family for userID.
func (h *AuthHandler) startSession(c *gin.Context, status int, userID string) {
	if err := h.StartSession(c, userID); err != nil {
		h.fail(c, "starting session", err)
		return
	}
	h.writeAccess(c, status, userID)
}

// StartSession sets fresh session cookies for userID (also used by the OIDC callback).
func (h *AuthHandler) StartSession(c *gin.Context, userID string) error {
	raw, hash, err := newRefreshToken()
	if err != nil {
		return err
	}
	if err := h.users.InsertRefreshToken(c.Request.Context(), hash, userID, uuid.NewString(), h.now().Add(h.cfg.RefreshTTL)); err != nil {
		return err
	}
	h.setCookie(c, RefreshCookie, raw, h.cfg.RefreshTTL)
	return nil
}

func (h *AuthHandler) writeSession(c *gin.Context, status int, userID, refreshRaw string) {
	h.setCookie(c, RefreshCookie, refreshRaw, h.cfg.RefreshTTL)
	h.writeAccess(c, status, userID)
}

func (h *AuthHandler) writeAccess(c *gin.Context, status int, userID string) {
	access, err := h.SetAccessCookie(c, userID)
	if err != nil {
		h.fail(c, "issuing access token", err)
		return
	}
	c.JSON(status, sessionResponse{
		AccessToken: access, TokenType: "Bearer", ExpiresIn: int(h.tokens.TTL().Seconds()), UserID: userID,
	})
}

// SetAccessCookie issues an access token and sets it as a cookie.
func (h *AuthHandler) SetAccessCookie(c *gin.Context, userID string) (string, error) {
	access, err := h.tokens.Issue(userID, h.now())
	if err != nil {
		return "", err
	}
	h.setCookie(c, auth.AccessCookie, access, h.tokens.TTL())
	return access, nil
}

// setCookie uses Path=/ because, behind the Vercel rewrite, the browser sees
// different paths than this service does.
func (h *AuthHandler) setCookie(c *gin.Context, name, value string, ttl time.Duration) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: name, Value: value, Path: "/", MaxAge: int(ttl.Seconds()),
		HttpOnly: true, Secure: h.cfg.Cookies.Secure, SameSite: http.SameSiteLaxMode,
	})
}

func (h *AuthHandler) clearCookies(c *gin.Context) {
	for _, name := range []string{auth.AccessCookie, RefreshCookie} {
		http.SetCookie(c.Writer, &http.Cookie{
			Name: name, Value: "", Path: "/", MaxAge: -1,
			HttpOnly: true, Secure: h.cfg.Cookies.Secure, SameSite: http.SameSiteLaxMode,
		})
	}
}

func (h *AuthHandler) fail(c *gin.Context, what string, err error) {
	h.logger.Error(what, "error", err)
	errorJSON(c, http.StatusInternalServerError, "internal_error", "Something went wrong")
}

// newRefreshToken returns a random token and the hash stored in the database.
func newRefreshToken() (raw, hash string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	raw = base64.RawURLEncoding.EncodeToString(b)
	return raw, hashToken(raw), nil
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
