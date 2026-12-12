package graph

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/uigs/pkg/models"
)

func degreeVC(t *testing.T) map[string]any {
	t.Helper()
	raw := `{
		"@context": ["https://www.w3.org/2018/credentials/v1"],
		"type": ["VerifiableCredential", "UniversityDegreeCredential"],
		"issuer": {"id": "did:example:university123", "name": "Example University"},
		"issuanceDate": "2024-01-15T00:00:00Z",
		"credentialSubject": {
			"id": "did:example:student456",
			"name": "John Doe",
			"email": "john.doe@example.com",
			"gpa": 3.8,
			"honours": true,
			"languages": ["en", "kn"],
			"degree": {"type": "BachelorDegree", "name": "Computer Science", "id": "deg-1"}
		}
	}`
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	return m
}

func TestDecompose_VC(t *testing.T) {
	msg := models.QueueMessage{EventID: "evt-1", UserID: "user-1", SourceType: models.SourceTypeVC, Payload: degreeVC(t)}

	got, err := Decompose(msg)
	if err != nil {
		t.Fatalf("Decompose: %v", err)
	}

	wantCred := Credential{
		EventID:      "evt-1",
		Issuer:       "did:example:university123",
		IssuerName:   "Example University",
		Type:         "UniversityDegreeCredential",
		IssuanceDate: "2024-01-15T00:00:00Z",
		Source:       "VC",
	}
	if got.Credential != wantCred {
		t.Errorf("credential = %+v, want %+v", got.Credential, wantCred)
	}

	// Top-level "id" is skipped; nested "degree.id" is kept (same as the Python engine).
	wantClaims := []Claim{
		{"degree.id", "deg-1"},
		{"degree.name", "Computer Science"},
		{"degree.type", "BachelorDegree"},
		{"email", "john.doe@example.com"},
		{"gpa", "3.8"},
		{"honours", "true"},
		{"languages", `["en","kn"]`},
		{"name", "John Doe"},
	}
	if !reflect.DeepEqual(got.Claims, wantClaims) {
		t.Errorf("claims =\n%v\nwant\n%v", got.Claims, wantClaims)
	}
}

func TestDecompose_IssuerAsStringAndGenericType(t *testing.T) {
	msg := models.QueueMessage{EventID: "e", UserID: "u", SourceType: models.SourceTypeVC, Payload: map[string]any{
		"type":              []any{"VerifiableCredential"},
		"issuer":            "did:example:issuer789",
		"credentialSubject": map[string]any{"name": "Jane"},
	}}
	got, err := Decompose(msg)
	if err != nil {
		t.Fatalf("Decompose: %v", err)
	}
	if got.Credential.Issuer != "did:example:issuer789" || got.Credential.IssuerName != "" {
		t.Errorf("issuer = %q/%q", got.Credential.Issuer, got.Credential.IssuerName)
	}
	if got.Credential.Type != "VerifiableCredential" {
		t.Errorf("type = %q, want VerifiableCredential", got.Credential.Type)
	}
}

func TestDecompose_OIDC(t *testing.T) {
	ts := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	msg := models.QueueMessage{EventID: "e", UserID: "u", SourceType: models.SourceTypeOIDC, Timestamp: ts, Payload: map[string]any{
		"iss": "https://accounts.google.com", "sub": "123", "email": "a@b.com", "name": "A B", "picture": nil,
	}}
	got, err := Decompose(msg)
	if err != nil {
		t.Fatalf("Decompose: %v", err)
	}
	if got.Credential.Type != "OIDCCredential" || got.Credential.Issuer != "https://accounts.google.com" {
		t.Errorf("credential = %+v", got.Credential)
	}
	if got.Credential.IssuanceDate != "2025-01-02T03:04:05Z" {
		t.Errorf("issuanceDate = %q", got.Credential.IssuanceDate)
	}
	want := []Claim{{"email", "a@b.com"}, {"name", "A B"}}
	if !reflect.DeepEqual(got.Claims, want) {
		t.Errorf("claims = %v, want %v (sub becomes the subject id, nil dropped)", got.Claims, want)
	}
}

func TestDecompose_Errors(t *testing.T) {
	tests := []struct {
		name    string
		msg     models.QueueMessage
		wantErr error
	}{
		{"missing ids", models.QueueMessage{SourceType: models.SourceTypeVC}, ErrInvalidEvent},
		{"manual source", models.QueueMessage{EventID: "e", UserID: "u", SourceType: models.SourceTypeManual}, ErrUnsupportedSource},
		{"no subject", models.QueueMessage{EventID: "e", UserID: "u", SourceType: models.SourceTypeVC, Payload: map[string]any{}}, ErrInvalidEvent},
		{"subject not object", models.QueueMessage{EventID: "e", UserID: "u", SourceType: models.SourceTypeVC, Payload: map[string]any{"credentialSubject": "x"}}, ErrInvalidEvent},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decompose(tc.msg)
			// Every decomposition failure must be permanent so the consumer dead-letters it.
			if !errors.Is(err, tc.wantErr) || !errors.Is(err, ErrInvalidEvent) {
				t.Errorf("err = %v, want %v (and ErrInvalidEvent)", err, tc.wantErr)
			}
		})
	}
}

func TestDecompose_RecordsSource(t *testing.T) {
	for _, src := range []models.SourceType{models.SourceTypeVC, models.SourceTypeOIDC} {
		msg := models.QueueMessage{EventID: "e", UserID: "u", SourceType: src, Payload: map[string]any{
			"iss": "https://accounts.google.com", "sub": "1", "email": "a@b.c",
			"issuer": "did:example:x", "issuanceDate": "2024-01-01",
			"credentialSubject": map[string]any{"name": "A"},
		}}
		d, err := Decompose(msg)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		if d.Credential.Source != string(src) {
			t.Errorf("Source = %q, want %q", d.Credential.Source, src)
		}
	}
}

func TestDecompose_SkipsBlankValuesAndReadsSingleType(t *testing.T) {
	d, err := Decompose(models.QueueMessage{EventID: "e", UserID: "u", SourceType: models.SourceTypeVC, Payload: map[string]any{
		"type":              "GymCredential",
		"issuer":            "did:example:gym",
		"credentialSubject": map[string]any{"name": "Jane", "email": "  ", "tags": []any{}, "active": false},
	}})
	if err != nil {
		t.Fatalf("Decompose: %v", err)
	}
	if want := []Claim{{"active", "false"}, {"name", "Jane"}}; !reflect.DeepEqual(d.Claims, want) {
		t.Errorf("claims = %v, want %v", d.Claims, want)
	}
	if d.Credential.Type != "GymCredential" {
		t.Errorf("type = %q", d.Credential.Type)
	}
}

func TestFingerprint(t *testing.T) {
	decompose := func(event string, change func(map[string]any)) string {
		payload := degreeVC(t)
		if change != nil {
			change(payload)
		}
		d, err := Decompose(models.QueueMessage{EventID: event, UserID: "u", SourceType: models.SourceTypeVC, Payload: payload})
		if err != nil {
			t.Fatal(err)
		}
		return d.Fingerprint()
	}
	first := decompose("e1", nil)
	if decompose("e2", nil) != first {
		t.Error("the same credential in another event must have the same fingerprint")
	}
	for name, change := range map[string]func(map[string]any){
		"reissued":    func(p map[string]any) { p["issuanceDate"] = "2025-01-15T00:00:00Z" },
		"other value": func(p map[string]any) { p["credentialSubject"].(map[string]any)["email"] = "new@example.com" },
	} {
		if decompose("e3", change) == first {
			t.Errorf("%s: fingerprint did not change", name)
		}
	}
}

func TestFingerprint_RepeatedSignInIsOneIdentity(t *testing.T) {
	signIn := func(event string, at time.Time) string {
		d, err := Decompose(models.QueueMessage{EventID: event, UserID: "u", SourceType: models.SourceTypeOIDC, Timestamp: at,
			Payload: map[string]any{"iss": "https://accounts.google.com", "sub": "1", "email": "a@example.com"}})
		if err != nil {
			t.Fatal(err)
		}
		return d.Fingerprint()
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if signIn("e1", now) != signIn("e2", now.Add(24*time.Hour)) {
		t.Error("signing in twice produced two different identities")
	}
}
