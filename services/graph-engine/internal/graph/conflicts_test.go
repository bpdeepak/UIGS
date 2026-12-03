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
			name:     "new claims are not compared with each other",
			newC:     []StoredClaim{{"n1", "phone", "1"}, {"n2", "phone", "2"}},
			existing: []StoredClaim{{"n1", "phone", "1"}, {"n2", "phone", "2"}},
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
