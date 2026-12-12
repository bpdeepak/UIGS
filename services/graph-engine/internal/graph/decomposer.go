// Package graph turns ingestion events into identity-graph nodes and edges.
package graph

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"

	"github.com/uigs/pkg/models"
)

// ErrInvalidEvent marks events that can never succeed, so retrying is pointless.
var ErrInvalidEvent = errors.New("invalid event")

// ErrUnsupportedSource marks events this engine cannot turn into claims.
var ErrUnsupportedSource = fmt.Errorf("%w: unsupported source type", ErrInvalidEvent)

// Credential is the graph representation of one ingested credential.
type Credential struct {
	EventID        string
	Issuer         string
	IssuerName     string
	Type           string
	IssuanceDate   string
	ExpirationDate string
	// Source is the queue source type. Only OIDC events come from a verified
	// sign-in callback; everything else is user-supplied.
	Source string
}

// Claim is one atomic attribute=value fact asserted by a credential.
type Claim struct {
	Attribute string
	Value     string
}

// Decomposition is everything one event contributes to a user's graph.
type Decomposition struct {
	UserID     string
	Credential Credential
	Claims     []Claim
}

// Fingerprint is equal for two uploads of the same credential, whatever event carried them.
func (d Decomposition) Fingerprint() string {
	c := d.Credential
	if c.Source == string(models.SourceTypeOIDC) {
		c.IssuanceDate = "" // the sign-in time: signing in again is not a new credential
	}
	parts := []string{c.Source, c.Issuer, c.IssuerName, c.Type, c.IssuanceDate, c.ExpirationDate}
	for _, claim := range d.Claims {
		parts = append(parts, claim.Attribute, claim.Value)
	}
	return derivedID(append([]string{"credential-content"}, parts...)...)
}

// Decompose converts a queue message into a credential and its flattened claims.
// It does no I/O, so it is fully unit-testable.
func Decompose(msg models.QueueMessage) (Decomposition, error) {
	if msg.EventID == "" || msg.UserID == "" {
		return Decomposition{}, fmt.Errorf("%w: event_id and user_id are required", ErrInvalidEvent)
	}

	var payload map[string]any
	switch msg.SourceType {
	case models.SourceTypeVC:
		payload = msg.Payload
	case models.SourceTypeOIDC:
		payload = oidcToVC(msg.Payload, msg.Timestamp.Format("2006-01-02T15:04:05Z07:00"))
	default:
		return Decomposition{}, fmt.Errorf("%w: %q", ErrUnsupportedSource, msg.SourceType)
	}

	subject, _ := payload["credentialSubject"].(map[string]any)
	if subject == nil {
		return Decomposition{}, fmt.Errorf("%w: credentialSubject missing or not an object", ErrInvalidEvent)
	}

	issuer, issuerName := issuerFields(payload["issuer"])
	cred := Credential{
		EventID:        msg.EventID,
		Issuer:         issuer,
		IssuerName:     issuerName,
		Type:           credentialType(payload["type"]),
		IssuanceDate:   stringField(payload, "issuanceDate"),
		ExpirationDate: stringField(payload, "expirationDate"),
		Source:         string(msg.SourceType),
	}

	var claims []Claim
	flatten("", subject, &claims)
	// Map iteration order is random; sorting keeps graph writes and tests deterministic.
	sort.Slice(claims, func(i, j int) bool { return claims[i].Attribute < claims[j].Attribute })

	return Decomposition{UserID: msg.UserID, Credential: cred, Claims: claims}, nil
}

// flatten turns nested objects into dot-notation claims, skipping the top-level subject id.
func flatten(prefix string, obj map[string]any, out *[]Claim) {
	for key, raw := range obj {
		attr := key
		if prefix != "" {
			attr = prefix + "." + key
		}
		if attr == "id" || models.IsEmptyValue(raw) { // a blank value must not contradict a real one
			continue
		}
		if nested, ok := raw.(map[string]any); ok {
			flatten(attr, nested, out)
			continue
		}
		*out = append(*out, Claim{Attribute: attr, Value: scalarString(raw)})
	}
}

func scalarString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	default:
		// Arrays (and anything unexpected) are stored as their JSON form.
		b, err := json.Marshal(t)
		if err != nil {
			return fmt.Sprint(t)
		}
		return string(b)
	}
}

func issuerFields(v any) (id, name string) {
	switch t := v.(type) {
	case string:
		return t, ""
	case map[string]any:
		id, _ = t["id"].(string)
		name, _ = t["name"].(string)
	}
	return id, name
}

// credentialType returns the most specific type, ignoring the generic "VerifiableCredential".
func credentialType(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	types, _ := v.([]any)
	for _, t := range types {
		if s, ok := t.(string); ok && s != "VerifiableCredential" {
			return s
		}
	}
	return "VerifiableCredential"
}

func stringField(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// oidcToVC maps standard OIDC ID-token claims onto a VC-shaped payload.
func oidcToVC(p map[string]any, issuedAt string) map[string]any {
	subject := map[string]any{}
	for _, k := range []string{"sub", "email", "name", "given_name", "family_name", "picture"} {
		if v, ok := p[k]; ok && v != nil {
			subject[k] = v
		}
	}
	if sub, ok := subject["sub"]; ok {
		subject["id"] = sub
		delete(subject, "sub")
	}
	issuer, _ := p["iss"].(string)
	if issuer == "" {
		issuer = "unknown"
	}
	return map[string]any{
		"type":              []any{"VerifiableCredential", "OIDCCredential"},
		"issuer":            issuer,
		"issuanceDate":      issuedAt,
		"credentialSubject": subject,
	}
}
