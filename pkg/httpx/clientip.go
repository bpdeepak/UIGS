package httpx

import (
	"crypto/subtle"
	"net/netip"
	"strings"

	"github.com/gin-gonic/gin"
)

// Headers between the frontend's proxy and ingestion. Only the proxy can set them:
// ClientIP drops them unless the secret matches.
const (
	ProxySecretHeader   = "X-Uigs-Proxy-Secret"
	ProxyClientIPHeader = "X-Uigs-Client-Ip"
	// ResolvedClientIPHeader carries ClientIP's answer; set gin's TrustedPlatform to it.
	ResolvedClientIPHeader = "X-Uigs-Resolved-Ip"
)

// ClientIP works out the visitor's IP once, before any handler runs.
//
// A request whose proxy secret matches came through the frontend, which passes the
// visitor's IP on. Any other request reached the service directly, so only
// platformHeader, a header the host overwrites on every request, is believed.
// Without either, gin falls back to the TCP peer.
func ClientIP(proxySecret, platformHeader string) gin.HandlerFunc {
	secret := []byte(proxySecret)
	return func(c *gin.Context) {
		h := c.Request.Header
		var ip string
		if len(secret) > 0 && subtle.ConstantTimeCompare([]byte(h.Get(ProxySecretHeader)), secret) == 1 {
			ip = h.Get(ProxyClientIPHeader)
		} else if platformHeader != "" {
			ip = h.Get(platformHeader)
		}
		// A caller's own copies must never reach a handler or gin's ClientIP.
		h.Del(ProxySecretHeader)
		h.Del(ProxyClientIPHeader)
		h.Del(ResolvedClientIPHeader)
		if addr, err := netip.ParseAddr(strings.TrimSpace(ip)); err == nil {
			h.Set(ResolvedClientIPHeader, addr.Unmap().String())
		}
		c.Next()
	}
}
