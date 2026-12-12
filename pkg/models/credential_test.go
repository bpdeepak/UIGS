package models

import (
	"encoding/json"
	"strings"
	"testing"
)

func validate(t *testing.T, overrides map[string]any) error {
	t.Helper()
	doc := map[string]any{
		"@context":          []any{"https://www.w3.org/2018/credentials/v1"},
		"type":              []any{"VerifiableCredential"},
		"issuer":            "did:example:issuer",
		"issuanceDate":      "2024-01-31T00:00:00Z",
		"credentialSubject": map[string]any{"id": "did:example:me", "name": "Jane"},
	}
	for k, v := range overrides {
		doc[k] = v
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var vc VerifiableCredential
	if err := json.Unmarshal(raw, &vc); err != nil {
		return err
	}
	return vc.Validate()
}

func TestValidate_AcceptsW3CShapes(t *testing.T) {
	for name, o := range map[string]map[string]any{
		"plain":             nil,
		"type as string":    {"type": "VerifiableCredential"},
		"context as string": {"@context": "https://www.w3.org/2018/credentials/v1"},
		"context object":    {"@context": []any{"https://www.w3.org/2018/credentials/v1", map[string]any{"ex": "https://ex.org/"}}},
		"issuer by name":    {"issuer": map[string]any{"name": "Example"}},
		"date only":         {"issuanceDate": "2024-01-31", "expirationDate": "2030-01-31"},
		"nested claim":      {"credentialSubject": map[string]any{"degree": map[string]any{"name": "BSc"}}},
		"false is a claim":  {"credentialSubject": map[string]any{"active": false}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := validate(t, o); err != nil {
				t.Errorf("rejected: %v", err)
			}
		})
	}
}

func TestValidate_Rejects(t *testing.T) {
	for name, tc := range map[string]struct {
		overrides map[string]any
		want      string
	}{
		"missing fields":   {map[string]any{"issuer": nil, "type": nil}, "missing type, issuer"},
		"issuer number":    {map[string]any{"issuer": 5}, "issuer"},
		"nameless issuer":  {map[string]any{"issuer": map[string]any{}}, "issuer"},
		"bad issue date":   {map[string]any{"issuanceDate": "yesterday"}, "issuanceDate"},
		"bad expiry date":  {map[string]any{"expirationDate": "soon"}, "expirationDate"},
		"only an id":       {map[string]any{"credentialSubject": map[string]any{"id": "x"}}, "credentialSubject"},
		"only blank facts": {map[string]any{"credentialSubject": map[string]any{"a": " ", "b": nil, "c": []any{}, "d": map[string]any{}}}, "credentialSubject"},
	} {
		t.Run(name, func(t *testing.T) {
			err := validate(t, tc.overrides)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}
