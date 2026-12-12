package graph

import (
	"fmt"
	"strings"
	"time"
)

// ParseExpiration accepts the date formats credentials use in practice. A bare
// date means the credential is valid through that whole day (UTC).
func ParseExpiration(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		return t.AddDate(0, 0, 1), nil
	}
	return time.Time{}, fmt.Errorf("unrecognised expiration date %q", s)
}

// IsExpired reports whether an expiration date has passed. Missing or
// unparseable dates never expire, matching what the scheduler does with them.
func IsExpired(expirationDate string, now time.Time) bool {
	if expirationDate == "" {
		return false
	}
	at, err := ParseExpiration(expirationDate)
	return err == nil && !now.Before(at)
}

// evidenceClaim is an existing claim plus what decides whether it still counts.
type evidenceClaim struct {
	StoredClaim
	Status         string
	ExpirationDate string // of the credential that supports the claim
}

// activeEvidence drops expired claims. It checks the date as well as the status
// because the scheduler marks claims expired only on its next tick.
func activeEvidence(rows []evidenceClaim, now time.Time) []StoredClaim {
	out := make([]StoredClaim, 0, len(rows))
	for _, r := range rows {
		if r.Status == "expired" || IsExpired(r.ExpirationDate, now) {
			continue
		}
		out = append(out, r.StoredClaim)
	}
	return out
}
