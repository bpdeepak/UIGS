package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

const secret = "test-secret-test-secret-test-secret!"

var t0 = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

func newTokens(t *testing.T) *Tokens {
	t.Helper()
	tk, err := NewTokens(secret, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

// forge builds a token with arbitrary header/claims, signed with key.
func forge(header, claims string, key []byte) string {
	in := b64.EncodeToString([]byte(header)) + "." + b64.EncodeToString([]byte(claims))
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(in))
	return in + "." + b64.EncodeToString(mac.Sum(nil))
}

func validClaims(exp time.Time) string {
	b, _ := json.Marshal(Claims{Subject: "user-1", Issuer: "uigs", Type: "access", IssuedAt: t0.Unix(), ExpiresAt: exp.Unix()})
	return string(b)
}

func TestNewTokens_RejectsShortSecret(t *testing.T) {
	if _, err := NewTokens("short", time.Minute); err == nil {
		t.Fatal("want error for short secret")
	}
}

func TestIssueVerifyRoundTrip(t *testing.T) {
	tk := newTokens(t)
	tok, err := tk.Issue("user-1", t0)
	if err != nil {
		t.Fatal(err)
	}
	c, err := tk.Verify(tok, t0.Add(time.Minute))
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if c.Subject != "user-1" || c.ExpiresAt != t0.Add(15*time.Minute).Unix() {
		t.Errorf("claims = %+v", c)
	}
}

func TestVerify_Rejects(t *testing.T) {
	tk := newTokens(t)
	good, _ := tk.Issue("user-1", t0)
	parts := strings.Split(good, ".")

	tests := []struct {
		name  string
		token string
		at    time.Time
	}{
		{"expired", good, t0.Add(16 * time.Minute)},
		{"alg none", b64.EncodeToString([]byte(`{"alg":"none"}`)) + "." + parts[1] + ".", t0},
		{"alg HS512 header with valid HS256 signature", forge(`{"alg":"HS512","typ":"JWT"}`, validClaims(t0.Add(time.Hour)), []byte(secret)), t0},
		{"wrong key", forge(`{"alg":"HS256","typ":"JWT"}`, validClaims(t0.Add(time.Hour)), []byte("another-secret-another-secret-xx")), t0},
		{"tampered claims", parts[0] + "." + b64.EncodeToString([]byte(`{"sub":"admin","iss":"uigs","typ":"access","exp":9999999999}`)) + "." + parts[2], t0},
		{"wrong issuer", forge(`{"alg":"HS256"}`, `{"sub":"u","iss":"evil","typ":"access","exp":9999999999}`, []byte(secret)), t0},
		{"refresh-type token", forge(`{"alg":"HS256"}`, `{"sub":"u","iss":"uigs","typ":"refresh","exp":9999999999}`, []byte(secret)), t0},
		{"empty subject", forge(`{"alg":"HS256"}`, `{"sub":"","iss":"uigs","typ":"access","exp":9999999999}`, []byte(secret)), t0},
		{"garbage", "not.a.jwt", t0},
		{"two parts", "a.b", t0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tk.Verify(tc.token, tc.at); !errors.Is(err, ErrInvalidToken) {
				t.Errorf("Verify = %v, want ErrInvalidToken", err)
			}
		})
	}
}

func TestRequireMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tk := newTokens(t)
	tok, _ := tk.Issue("user-1", t0)

	newRouter := func(opts Options) *gin.Engine {
		opts.Now = func() time.Time { return t0 }
		r := gin.New()
		r.GET("/me", Require(tk, opts), func(c *gin.Context) {
			id, _ := UserID(c.Request.Context())
			c.String(http.StatusOK, id)
		})
		return r
	}

	tests := []struct {
		name       string
		opts       Options
		header     string
		cookie     string
		wantStatus int
		wantBody   string
	}{
		{"bearer header", Options{}, "Bearer " + tok, "", 200, "user-1"},
		{"cookie", Options{}, "", tok, 200, "user-1"},
		{"no token", Options{}, "", "", 401, ""},
		{"bad token", Options{}, "Bearer x.y.z", "", 401, ""},
		{"anonymous dev fallback", Options{AnonymousUserID: "demo"}, "", "", 200, "demo"},
		{"bad token is rejected even with fallback", Options{AnonymousUserID: "demo"}, "Bearer x.y.z", "", 401, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/me", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			if tc.cookie != "" {
				req.AddCookie(&http.Cookie{Name: AccessCookie, Value: tc.cookie})
			}
			w := httptest.NewRecorder()
			newRouter(tc.opts).ServeHTTP(w, req)
			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", w.Code, tc.wantStatus)
			}
			if tc.wantBody != "" && w.Body.String() != tc.wantBody {
				t.Errorf("body = %q, want %q", w.Body.String(), tc.wantBody)
			}
		})
	}
}
