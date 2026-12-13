package httpx

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

const proxySecret = "proxy-secret-proxy-secret-proxy-secret"

func TestClientIP(t *testing.T) {
	tests := []struct {
		name     string
		secret   string
		platform string
		headers  map[string]string
		want     string
	}{
		{
			name:     "through the proxy",
			secret:   proxySecret,
			platform: "CF-Connecting-IP",
			headers:  map[string]string{ProxySecretHeader: proxySecret, ProxyClientIPHeader: "203.0.113.7", "CF-Connecting-IP": "198.51.100.1"},
			want:     "203.0.113.7",
		},
		{
			name:     "direct caller forging the proxy headers",
			secret:   proxySecret,
			platform: "CF-Connecting-IP",
			headers:  map[string]string{ProxySecretHeader: "guess", ProxyClientIPHeader: "203.0.113.7", "CF-Connecting-IP": "198.51.100.9"},
			want:     "198.51.100.9",
		},
		{
			name:     "direct caller forging the resolved header",
			secret:   proxySecret,
			platform: "CF-Connecting-IP",
			headers:  map[string]string{ResolvedClientIPHeader: "203.0.113.7", "CF-Connecting-IP": "198.51.100.9"},
			want:     "198.51.100.9",
		},
		{
			name:     "no secret configured ignores the proxy headers",
			platform: "CF-Connecting-IP",
			headers:  map[string]string{ProxySecretHeader: "", ProxyClientIPHeader: "203.0.113.7", "CF-Connecting-IP": "198.51.100.9"},
			want:     "198.51.100.9",
		},
		{
			name:    "nothing configured uses the TCP peer",
			headers: map[string]string{ProxyClientIPHeader: "203.0.113.7", "X-Forwarded-For": "203.0.113.8"},
			want:    "192.0.2.1",
		},
		{
			name:     "garbage falls back to the TCP peer",
			secret:   proxySecret,
			platform: "CF-Connecting-IP",
			headers:  map[string]string{ProxySecretHeader: proxySecret, ProxyClientIPHeader: "not-an-ip"},
			want:     "192.0.2.1",
		},
		{
			name:    "IPv6",
			secret:  proxySecret,
			headers: map[string]string{ProxySecretHeader: proxySecret, ProxyClientIPHeader: " 2001:db8::1 "},
			want:    "2001:db8::1",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			r := gin.New()
			if err := r.SetTrustedProxies(nil); err != nil {
				t.Fatal(err)
			}
			r.TrustedPlatform = ResolvedClientIPHeader
			r.Use(ClientIP(tc.secret, tc.platform))
			var got string
			var leaked []string
			r.GET("/", func(c *gin.Context) {
				got = c.ClientIP()
				for _, h := range []string{ProxySecretHeader, ProxyClientIPHeader} {
					if c.GetHeader(h) != "" {
						leaked = append(leaked, h)
					}
				}
			})
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = "192.0.2.1:4321"
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			r.ServeHTTP(httptest.NewRecorder(), req)
			if got != tc.want {
				t.Errorf("ClientIP = %q, want %q", got, tc.want)
			}
			if len(leaked) > 0 {
				t.Errorf("handler saw %v", leaked)
			}
		})
	}
}
