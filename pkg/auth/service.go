package auth

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

// Headers that carry a service request's signature.
const (
	TimestampHeader = "X-UIGS-Timestamp"
	SignatureHeader = "X-UIGS-Signature"
)

// maxSkew bounds clock drift between services and how long a captured request stays usable.
const maxSkew = 5 * time.Minute

// maxServiceBody caps what the middleware buffers to check a signature.
const maxServiceBody = 64 << 10

var errBadServiceSignature = errors.New("invalid service signature")

// ServiceKey signs and verifies requests between our own services (HMAC-SHA256).
type ServiceKey struct {
	secret []byte
}

// NewServiceKey rejects secrets shorter than 32 bytes.
func NewServiceKey(secret string) (*ServiceKey, error) {
	if len(secret) < minSecretSize {
		return nil, fmt.Errorf("service secret must be at least %d bytes", minSecretSize)
	}
	return &ServiceKey{secret: []byte(secret)}, nil
}

// Sign sets the timestamp and signature headers for req with the given body.
func (k *ServiceKey) Sign(req *http.Request, body []byte, now time.Time) {
	ts := strconv.FormatInt(now.Unix(), 10)
	req.Header.Set(TimestampHeader, ts)
	req.Header.Set(SignatureHeader, hex.EncodeToString(k.mac(ts, req.Method, req.URL.Path, body)))
}

// Verify checks req's signature over method, path, timestamp and body.
func (k *ServiceKey) Verify(req *http.Request, body []byte, now time.Time) error {
	ts := req.Header.Get(TimestampHeader)
	unix, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return errBadServiceSignature
	}
	if skew := now.Sub(time.Unix(unix, 0)); skew > maxSkew || skew < -maxSkew {
		return fmt.Errorf("%w: timestamp outside the allowed window", errBadServiceSignature)
	}
	got, err := hex.DecodeString(req.Header.Get(SignatureHeader))
	if err != nil || !hmac.Equal(got, k.mac(ts, req.Method, req.URL.Path, body)) {
		return errBadServiceSignature
	}
	return nil
}

func (k *ServiceKey) mac(ts, method, path string, body []byte) []byte {
	bodyHash := sha256.Sum256(body)
	m := hmac.New(sha256.New, k.secret)
	fmt.Fprintf(m, "%s\n%s\n%s\n%x", ts, method, path, bodyHash)
	return m.Sum(nil)
}

// RequireService rejects requests that are not signed with k; the body stays readable.
// A signed request can be replayed within maxSkew, so routes behind it must be idempotent.
func RequireService(k *ServiceKey, now func() time.Time) gin.HandlerFunc {
	if now == nil {
		now = time.Now
	}
	return func(c *gin.Context) {
		body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxServiceBody+1))
		if err != nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "unreadable_body"})
			return
		}
		if len(body) > maxServiceBody {
			c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"error": "body_too_large"})
			return
		}
		if err := k.Verify(c.Request, body, now()); err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(body))
		c.Next()
	}
}
