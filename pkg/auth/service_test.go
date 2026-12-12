package auth

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

const serviceSecret = "internal-secret-0123456789abcdef0123456789"

func newServiceKey(t *testing.T, secret string) *ServiceKey {
	t.Helper()
	k, err := NewServiceKey(secret)
	if err != nil {
		t.Fatalf("NewServiceKey: %v", err)
	}
	return k
}

func signedRequest(t *testing.T, k *ServiceKey, method, path, body string, at time.Time) *http.Request {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	k.Sign(req, []byte(body), at)
	return req
}

func TestNewServiceKey_RejectsShortSecret(t *testing.T) {
	if _, err := NewServiceKey("too-short"); err == nil {
		t.Fatal("want an error for a secret under 32 bytes")
	}
}

func TestServiceKey_Verify(t *testing.T) {
	k := newServiceKey(t, serviceSecret)
	now := time.Unix(1_800_000_000, 0)
	const path, body = "/internal/v1/decisions", `{"a":1}`

	tests := []struct {
		name    string
		req     func() *http.Request
		body    string
		wantErr bool
	}{
		{"valid", func() *http.Request { return signedRequest(t, k, "POST", path, body, now) }, body, false},
		{"tampered body", func() *http.Request { return signedRequest(t, k, "POST", path, body, now) }, `{"a":2}`, true},
		{"other method", func() *http.Request {
			r := signedRequest(t, k, "POST", path, body, now)
			r.Method = "PUT"
			return r
		}, body, true},
		{"other path", func() *http.Request {
			r := signedRequest(t, k, "POST", path, body, now)
			r.URL.Path = "/internal/v1/other"
			return r
		}, body, true},
		{"stale timestamp", func() *http.Request { return signedRequest(t, k, "POST", path, body, now.Add(-6*time.Minute)) }, body, true},
		{"future timestamp", func() *http.Request { return signedRequest(t, k, "POST", path, body, now.Add(6*time.Minute)) }, body, true},
		{"other key", func() *http.Request {
			return signedRequest(t, newServiceKey(t, strings.Repeat("x", 40)), "POST", path, body, now)
		}, body, true},
		{"missing headers", func() *http.Request { return httptest.NewRequest("POST", path, nil) }, body, true},
		{"garbage signature", func() *http.Request {
			r := signedRequest(t, k, "POST", path, body, now)
			r.Header.Set(SignatureHeader, "zz")
			return r
		}, body, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := k.Verify(tc.req(), []byte(tc.body), now)
			if (err != nil) != tc.wantErr {
				t.Errorf("Verify error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestRequireService(t *testing.T) {
	gin.SetMode(gin.TestMode)
	k := newServiceKey(t, serviceSecret)
	now := time.Unix(1_800_000_000, 0)

	r := gin.New()
	r.POST("/internal/x", RequireService(k, func() time.Time { return now }), func(c *gin.Context) {
		body, err := io.ReadAll(c.Request.Body)
		if err != nil {
			t.Errorf("reading body in handler: %v", err)
		}
		c.String(http.StatusOK, string(body))
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, signedRequest(t, k, "POST", "/internal/x", "hello", now))
	if w.Code != http.StatusOK || w.Body.String() != "hello" {
		t.Errorf("signed request: %d %q, want 200 with the body intact", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("POST", "/internal/x", bytes.NewBufferString("hello")))
	if w.Code != http.StatusUnauthorized {
		t.Errorf("unsigned request: %d, want 401", w.Code)
	}
}
