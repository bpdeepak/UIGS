package httpx

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestCORS(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name        string
		allowed     []string
		origin      string
		wantOrigin  string
		wantCookies bool
	}{
		{"allowed origin echoed with credentials", []string{"https://app.example.com/"}, "https://app.example.com", "https://app.example.com", true},
		{"unknown origin gets nothing", []string{"https://app.example.com"}, "https://evil.example.com", "", false},
		{"wildcard without credentials", []string{"*"}, "https://anything.example.com", "*", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			r.Use(CORS(tc.allowed))
			r.GET("/", func(c *gin.Context) { c.Status(http.StatusOK) })
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Origin", tc.origin)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if got := w.Header().Get("Access-Control-Allow-Origin"); got != tc.wantOrigin {
				t.Errorf("Allow-Origin = %q, want %q", got, tc.wantOrigin)
			}
			if got := w.Header().Get("Access-Control-Allow-Credentials") == "true"; got != tc.wantCookies {
				t.Errorf("Allow-Credentials = %v, want %v", got, tc.wantCookies)
			}
		})
	}
}
