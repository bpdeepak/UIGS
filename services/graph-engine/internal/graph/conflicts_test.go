package graph

import (
	"reflect"
	"testing"
)

func TestNormalizeValue(t *testing.T) {
	tests := []struct{ in, want string }{
		{"  John   Doe ", "john doe"},
		{"JOHN DOE", "john doe"},
		{"1990-01-15", "1990-01-15"},
		{"1990/01/15", "1990-01-15"},
		{"1990-01-15T00:00:00Z", "1990-01-15"},
		{"January 15, 1990", "1990-01-15"},
		{"15 January 1990", "1990-01-15"},
		{"15/01/1990", "15/01/1990"}, // ambiguous DD/MM is not treated as a date
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			if got := NormalizeValue(tc.in); got != tc.want {
				t.Errorf("NormalizeValue(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestFindConflicts(t *testing.T) {
	tests := []struct {
		name     string
		newC     []StoredClaim
		existing []StoredClaim
		want     []ConflictPair
	}{
		{
			name:     "same attribute different value",
			newC:     []StoredClaim{{"n1", "dob", "1991-02-02"}},
			existing: []StoredClaim{{"e1", "dob", "1990-01-01"}},
			want:     []ConflictPair{{"n1", "e1", "dob"}},
		},
		{
			name:     "same value is not a conflict",
			newC:     []StoredClaim{{"n1", "name", "John Doe"}},
			existing: []StoredClaim{{"e1", "name", "John Doe"}},
		},
		{
			name:     "cosmetic differences are not a conflict",
			newC:     []StoredClaim{{"n1", "dob", "January 1, 1990"}},
			existing: []StoredClaim{{"e1", "dob", "1990-01-01T00:00:00Z"}},
		},
		{
			name:     "different attributes never conflict",
			newC:     []StoredClaim{{"n1", "email", "a@x.com"}},
			existing: []StoredClaim{{"e1", "name", "b"}},
		},
		{
			name:     "multiple conflicts for same attribute",
			newC:     []StoredClaim{{"n1", "dob", "1992-03-03"}},
			existing: []StoredClaim{{"e1", "dob", "1990-01-01"}, {"e2", "dob", "1991-02-02"}},
			want:     []ConflictPair{{"n1", "e1", "dob"}, {"n1", "e2", "dob"}},
		},
		{
			name:     "facts that can have several values never conflict",
			newC:     []StoredClaim{{"n1", "degree.name", "MSc"}, {"n2", "skills", `["Go"]`}},
			existing: []StoredClaim{{"e1", "degree.name", "BSc"}, {"e2", "skills", `["Rust"]`}},
		},
		{
			name:     "new claims are not compared with each other",
			newC:     []StoredClaim{{"n1", "email", "1"}, {"n2", "email", "2"}},
			existing: []StoredClaim{{"n1", "email", "1"}, {"n2", "email", "2"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := FindConflicts(tc.newC, tc.existing)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("FindConflicts = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsSingleValued(t *testing.T) {
	for attribute, want := range map[string]bool{
		"name": true, "givenName": true, "given_name": true, "dateOfBirth": true, "email": true,
		"degree.name": false, "skills": false, "position": false, "documentNumber": false,
	} {
		if got := IsSingleValued(attribute); got != want {
			t.Errorf("IsSingleValued(%q) = %v, want %v", attribute, got, want)
		}
	}
}
