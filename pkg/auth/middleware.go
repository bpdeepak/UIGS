package auth

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// AccessCookie is the httpOnly cookie that carries the access token in browsers.
const AccessCookie = "uigs_access"

type ctxKey struct{}

// UserID returns the authenticated user stored in ctx by the middleware.
func UserID(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(ctxKey{}).(string)
	return id, ok && id != ""
}

// WithUserID stores a user id in ctx (used by the middleware and by tests).
func WithUserID(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, ctxKey{}, userID)
}

type revealKey struct{}

// RevealPrivate reports whether the caller asked to see private values in full.
// It is the dashboard's "show private details" switch, sent with the request so an
// answer can respect it.
func RevealPrivate(ctx context.Context) bool {
	reveal, _ := ctx.Value(revealKey{}).(bool)
	return reveal
}

// WithRevealPrivate stores the caller's privacy choice in ctx.
func WithRevealPrivate(ctx context.Context, reveal bool) context.Context {
	return context.WithValue(ctx, revealKey{}, reveal)
}

// Options tune the middleware.
type Options struct {
	// AnonymousUserID, if set, is used when no token is sent. For local
	// development only; production config refuses to start with it.
	AnonymousUserID string
	Now             func() time.Time
}

// Require rejects requests without a valid token (cookie or Bearer header) and
// stores the user id in both the Gin context and the request context.
func Require(tokens *Tokens, opts Options) gin.HandlerFunc {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return func(c *gin.Context) {
		raw := bearer(c.GetHeader("Authorization"))
		if raw == "" {
			raw, _ = c.Cookie(AccessCookie)
		}

		var userID string
		switch {
		case raw != "":
			claims, err := tokens.Verify(raw, now())
			if err != nil {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "message": "invalid or expired token"})
				return
			}
			userID = claims.Subject
		case opts.AnonymousUserID != "":
			userID = opts.AnonymousUserID
		default:
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "message": "authentication required"})
			return
		}

		c.Set("user_id", userID)
		c.Request = c.Request.WithContext(WithUserID(c.Request.Context(), userID))
		c.Next()
	}
}

func bearer(header string) string {
	const prefix = "Bearer "
	if len(header) > len(prefix) && strings.EqualFold(header[:len(prefix)], prefix) {
		return strings.TrimSpace(header[len(prefix):])
	}
	return ""
}
