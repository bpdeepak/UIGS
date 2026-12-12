package graph

import (
	"testing"

	"github.com/google/uuid"
)

func TestDerivedIDs(t *testing.T) {
	ids := map[string]string{
		"credential":       CredentialID("ev1"),
		"claim":            ClaimID("ev1", "name"),
		"other claim":      ClaimID("ev1", "dob"),
		"other event":      ClaimID("ev2", "name"),
		"edge":             EdgeID("SUPPORTS", "a", "b"),
		"reversed edge":    EdgeID("SUPPORTS", "b", "a"),
		"conflict":         ConflictID("a", "b"),
		"ambiguous join 1": ClaimID("ev", "1name"),
		"ambiguous join 2": ClaimID("ev1", "name"),
	}
	seen := map[string]string{}
	for name, id := range ids {
		if u, err := uuid.Parse(id); err != nil || u.Version() != 5 {
			t.Errorf("%s: %q is not a version 5 UUID (%v)", name, id, err)
		}
		if name == "ambiguous join 2" {
			continue // same inputs as "claim" on purpose
		}
		if prev, dup := seen[id]; dup {
			t.Errorf("%s and %s share id %s", name, prev, id)
		}
		seen[id] = name
	}
	if CredentialID("ev1") != ids["credential"] || ClaimID("ev1", "name") != ids["claim"] {
		t.Error("derived ids are not stable")
	}
	if ConflictID("a", "b") != ConflictID("b", "a") {
		t.Error("ConflictID depends on argument order")
	}
}
