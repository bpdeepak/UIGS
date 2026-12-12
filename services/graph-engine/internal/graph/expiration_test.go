package graph

import (
	"reflect"
	"testing"
	"time"
)

func TestParseExpiration(t *testing.T) {
	tests := []struct {
		in   string
		want time.Time
		ok   bool
	}{
		{"2026-06-01T10:00:00Z", time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC), true},
		{"2026-06-01T10:00:00", time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC), true},
		{"2026-06-01", time.Date(2026, 6, 2, 0, 0, 0, 0, time.UTC), true},
		{"June 2026", time.Time{}, false},
	}
	for _, tc := range tests {
		got, err := ParseExpiration(tc.in)
		if (err == nil) != tc.ok || !got.Equal(tc.want) {
			t.Errorf("ParseExpiration(%q) = %v, %v; want %v ok=%v", tc.in, got, err, tc.want, tc.ok)
		}
	}
}

func TestIsExpired(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		date string
		want bool
	}{
		{"no expiration date", "", false},
		{"unparseable date never expires", "June 2026", false},
		{"past timestamp", "2026-06-01T11:59:59Z", true},
		{"exactly now", "2026-06-01T12:00:00Z", true},
		{"future timestamp", "2026-06-01T12:00:01Z", false},
		{"bare date is valid through that day", "2026-06-01", false},
		{"bare date of yesterday", "2026-05-31", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsExpired(tc.date, now); got != tc.want {
				t.Errorf("IsExpired(%q) = %v, want %v", tc.date, got, tc.want)
			}
		})
	}
}

func TestActiveEvidence(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	rows := []evidenceClaim{
		{StoredClaim{"c1", "dob", "1990-01-01"}, "active", ""},
		{StoredClaim{"c2", "dob", "1990-01-02"}, "expired", ""},
		// Past its date but the ticker has not run yet: still not evidence.
		{StoredClaim{"c3", "dob", "1990-01-03"}, "active", "2025-01-01"},
		{StoredClaim{"c4", "dob", "1990-01-04"}, "active", "2027-01-01"},
	}
	want := []StoredClaim{{"c1", "dob", "1990-01-01"}, {"c4", "dob", "1990-01-04"}}
	if got := activeEvidence(rows, now); !reflect.DeepEqual(got, want) {
		t.Errorf("activeEvidence = %v, want %v", got, want)
	}
}
