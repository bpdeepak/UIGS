// Package models holds types shared across UIGS services (queue contract, VCs).
package models

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// VerifiableCredential represents a W3C Verifiable Credential.
type VerifiableCredential struct {
	Context           OneOrMany[any]         `json:"@context"` // URLs or inline objects
	Type              OneOrMany[string]      `json:"type"`
	ID                string                 `json:"id,omitempty"`
	Issuer            interface{}            `json:"issuer"` // Can be string or object
	IssuanceDate      string                 `json:"issuanceDate"`
	ExpirationDate    string                 `json:"expirationDate,omitempty"`
	CredentialSubject map[string]interface{} `json:"credentialSubject"`
	Proof             *Proof                 `json:"proof,omitempty"`
}

// OneOrMany reads a JSON value that the W3C data model allows to be a single item or a list.
type OneOrMany[T any] []T

func (o *OneOrMany[T]) UnmarshalJSON(b []byte) error {
	if trimmed := bytes.TrimSpace(b); len(trimmed) > 0 && trimmed[0] == '[' {
		return json.Unmarshal(b, (*[]T)(o))
	}
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		*o = nil
		return nil
	}
	var one T
	if err := json.Unmarshal(b, &one); err != nil {
		return err
	}
	*o = OneOrMany[T]{one}
	return nil
}

// Proof represents the cryptographic proof of a Verifiable Credential.
type Proof struct {
	Type               string `json:"type"`
	Created            string `json:"created"`
	VerificationMethod string `json:"verificationMethod"`
	ProofPurpose       string `json:"proofPurpose,omitempty"`
	ProofValue         string `json:"proofValue"`
}

// GetIssuerID extracts the issuer identifier from the issuer field.
func (vc *VerifiableCredential) GetIssuerID() string {
	switch v := vc.Issuer.(type) {
	case string:
		return v
	case map[string]interface{}:
		if id, ok := v["id"].(string); ok {
			return id
		}
	}
	return ""
}

// Validate returns a message a person can act on, or nil if the credential can be ingested.
func (vc *VerifiableCredential) Validate() error {
	var missing []string
	for _, f := range []struct {
		name string
		ok   bool
	}{
		{"@context", len(vc.Context) > 0},
		{"type", len(vc.Type) > 0},
		{"issuer", vc.Issuer != nil},
		{"issuanceDate", vc.IssuanceDate != ""},
		{"credentialSubject", vc.CredentialSubject != nil},
	} {
		if !f.ok {
			missing = append(missing, f.name)
		}
	}
	if len(missing) > 0 {
		return errors.New("credential is missing " + strings.Join(missing, ", "))
	}
	if !vc.hasNamedIssuer() {
		return errors.New("issuer must be an identifier, or an object with an id or a name")
	}
	if !IsCredentialDate(vc.IssuanceDate) {
		return errors.New("issuanceDate must be a date such as 2024-01-31 or 2024-01-31T00:00:00Z")
	}
	if vc.ExpirationDate != "" && !IsCredentialDate(vc.ExpirationDate) {
		return errors.New("expirationDate must be a date such as 2024-01-31 or 2024-01-31T00:00:00Z")
	}
	if !hasClaims(vc.CredentialSubject, true) {
		return errors.New("credentialSubject does not say anything about you")
	}
	return nil
}

func (vc *VerifiableCredential) hasNamedIssuer() bool {
	if strings.TrimSpace(vc.GetIssuerID()) != "" {
		return true
	}
	return strings.TrimSpace(vc.GetIssuerName()) != ""
}

// GetIssuerName returns the issuer's display name, or "" if it only has an identifier.
func (vc *VerifiableCredential) GetIssuerName() string {
	issuer, _ := vc.Issuer.(map[string]interface{})
	name, _ := issuer["name"].(string)
	return name
}

// IsCredentialDate reports whether s is a date format credentials use in practice.
func IsCredentialDate(s string) bool {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", time.DateOnly} {
		if _, err := time.Parse(layout, strings.TrimSpace(s)); err == nil {
			return true
		}
	}
	return false
}

// IsEmptyValue reports whether a subject value states nothing: null, blank text or an empty list.
func IsEmptyValue(v interface{}) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(t) == ""
	case []interface{}:
		return len(t) == 0
	}
	return false
}

// hasClaims mirrors how the graph engine flattens a subject; the top-level id is not a claim.
func hasClaims(subject map[string]interface{}, top bool) bool {
	for key, value := range subject {
		if (top && key == "id") || IsEmptyValue(value) {
			continue
		}
		nested, ok := value.(map[string]interface{})
		if !ok || hasClaims(nested, false) {
			return true
		}
	}
	return false
}

// OIDCClaims represents claims extracted from an OIDC ID Token.
type OIDCClaims struct {
	Issuer        string `json:"iss"`
	Subject       string `json:"sub"`
	Audience      string `json:"aud"`
	Expiration    int64  `json:"exp"`
	IssuedAt      int64  `json:"iat"`
	Email         string `json:"email,omitempty"`
	EmailVerified bool   `json:"email_verified,omitempty"`
	Name          string `json:"name,omitempty"`
	Picture       string `json:"picture,omitempty"`
	GivenName     string `json:"given_name,omitempty"`
	FamilyName    string `json:"family_name,omitempty"`
}
