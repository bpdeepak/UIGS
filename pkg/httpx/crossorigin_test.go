package httpx

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestCrossOrigin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mw, err := CrossOrigin([]string{"https://uigs.vercel.app/"})
	if err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.Use(mw)
	r.POST("/login", func(c *gin.Context) { c.Status(http.StatusOK) })
	r.GET("/login", func(c *gin.Context) { c.Status(http.StatusOK) })

	tests := []struct {
		name    string
		method  string
		headers map[string]string
		want    int
	}{
		{"cross-site form post is refused", http.MethodPost, map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}, http.StatusForbidden},
		{"same-origin browser post", http.MethodPost, map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusOK},
		{"the frontend through its proxy", http.MethodPost, map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://uigs.vercel.app"}, http.StatusOK},
		{"old browser, foreign origin", http.MethodPost, map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"non-browser client", http.MethodPost, nil, http.StatusOK},
		{"safe methods always pass", http.MethodGet, map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "http://uigs-ingestion.onrender.com/login", nil)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Errorf("status %d, want %d", w.Code, tc.want)
			}
		})
	}

	if _, err := CrossOrigin([]string{"not a url"}); err == nil {
		t.Error("an invalid trusted origin was accepted")
	}
}
