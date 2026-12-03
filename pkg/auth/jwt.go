// Package auth issues and verifies UIGS access tokens and provides Gin middleware.
//
// JWTs are hand-rolled with crypto/hmac instead of a library: the format is
// tiny, and owning the verifier makes the security rules explicit (HS256 only,
// constant-time signature check, issuer and expiry enforced).
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	issuer        = "uigs"
	tokenTypeAcc  = "access"
	clockSkew     = 30 * time.Second
	minSecretSize = 32
)

// ErrInvalidToken covers every reason a token is rejected; callers should not leak which.
var ErrInvalidToken = errors.New("invalid token")

// Claims is what an access token asserts.
type Claims struct {
	Subject   string `json:"sub"`
	Issuer    string `json:"iss"`
	Type      string `json:"typ"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
}

// Tokens signs and verifies access tokens with one shared HS256 secret.
type Tokens struct {
	secret []byte
	ttl    time.Duration
}

// NewTokens returns a signer/verifier. Short secrets are rejected outright.
func NewTokens(secret string, ttl time.Duration) (*Tokens, error) {
	if len(secret) < minSecretSize {
		return nil, fmt.Errorf("JWT secret must be at least %d bytes", minSecretSize)
	}
	return &Tokens{secret: []byte(secret), ttl: ttl}, nil
}

// TTL is how long issued access tokens live.
func (t *Tokens) TTL() time.Duration { return t.ttl }

var b64 = base64.RawURLEncoding

// fixedHeader is the only header we ever issue or accept.
var fixedHeader = b64.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))

// Issue creates an access token for userID.
func (t *Tokens) Issue(userID string, now time.Time) (string, error) {
	if userID == "" {
		return "", errors.New("empty subject")
	}
	payload, err := json.Marshal(Claims{
		Subject: userID, Issuer: issuer, Type: tokenTypeAcc,
		IssuedAt: now.Unix(), ExpiresAt: now.Add(t.ttl).Unix(),
	})
	if err != nil {
		return "", fmt.Errorf("encoding claims: %w", err)
	}
	signingInput := fixedHeader + "." + b64.EncodeToString(payload)
	return signingInput + "." + b64.EncodeToString(t.sign(signingInput)), nil
}

// Verify checks the signature, algorithm, issuer, type and expiry.
func (t *Tokens) Verify(token string, now time.Time) (Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Claims{}, ErrInvalidToken
	}

	// Pin the algorithm by decoding the header rather than trusting it: this is
	// what blocks "alg":"none" and RS256/HS256 confusion attacks.
	var header struct {
		Alg string `json:"alg"`
	}
	rawHeader, err := b64.DecodeString(parts[0])
	if err != nil || json.Unmarshal(rawHeader, &header) != nil || header.Alg != "HS256" {
		return Claims{}, ErrInvalidToken
	}

	sig, err := b64.DecodeString(parts[2])
	if err != nil || !hmac.Equal(sig, t.sign(parts[0]+"."+parts[1])) {
		return Claims{}, ErrInvalidToken
	}

	var c Claims
	rawClaims, err := b64.DecodeString(parts[1])
	if err != nil || json.Unmarshal(rawClaims, &c) != nil {
		return Claims{}, ErrInvalidToken
	}
	if c.Issuer != issuer || c.Type != tokenTypeAcc || c.Subject == "" {
		return Claims{}, ErrInvalidToken
	}
	if now.Add(-clockSkew).Unix() >= c.ExpiresAt {
		return Claims{}, ErrInvalidToken
	}
	return c, nil
}

func (t *Tokens) sign(input string) []byte {
	mac := hmac.New(sha256.New, t.secret)
	mac.Write([]byte(input))
	return mac.Sum(nil)
}
