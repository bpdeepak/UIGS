package graph

import (
	"strings"
	"time"
)

// StoredClaim is a claim that already exists in the graph.
type StoredClaim struct {
	NodeID    string
	Attribute string
	Value     string
}

// ConflictPair links a newly written claim to an existing one it contradicts.
type ConflictPair struct {
	NewID      string
	ExistingID string
	Attribute  string
}

// dateLayouts are normalised to YYYY-MM-DD before comparing. DD/MM vs MM/DD
// forms are left out on purpose: they are ambiguous.
var dateLayouts = []string{
	time.RFC3339,
	"2006-01-02",
	"2006/01/02",
	"January 2, 2006",
	"Jan 2, 2006",
	"2 January 2006",
}

// NormalizeValue makes cosmetically different values compare equal
// (case, surrounding/inner whitespace, common date formats).
func NormalizeValue(v string) string {
	v = strings.Join(strings.Fields(v), " ")
	for _, layout := range dateLayouts {
		if t, err := time.Parse(layout, v); err == nil {
			return t.Format("2006-01-02")
		}
	}
	return strings.ToLower(v)
}

// singleValued lists facts a person has only one true value for. Two degrees, jobs or
// skill lists are both true at once, so any other attribute never conflicts.
var singleValued = map[string]bool{
	"name": true, "fullname": true, "givenname": true, "firstname": true, "middlename": true,
	"familyname": true, "lastname": true, "surname": true,
	"dateofbirth": true, "birthdate": true, "dob": true, "placeofbirth": true, "birthplace": true,
	"gender": true, "sex": true, "nationality": true, "email": true, "emailaddress": true,
}

// IsSingleValued reports whether two different values of attribute contradict each other.
// Spelling variants (givenName, given_name) count as one; nested facts (degree.name) never match.
func IsSingleValued(attribute string) bool {
	return singleValued[strings.ToLower(strings.NewReplacer("_", "", "-", "", " ", "").Replace(attribute))]
}

// FindConflicts pairs each new claim of a single-valued attribute with every existing
// claim of the same attribute whose normalised value differs. Claims listed in newIDs are never
// compared with each other, so one credential cannot conflict with itself.
func FindConflicts(newClaims []StoredClaim, existing []StoredClaim) []ConflictPair {
	isNew := make(map[string]bool, len(newClaims))
	for _, c := range newClaims {
		isNew[c.NodeID] = true
	}

	byAttr := make(map[string][]StoredClaim)
	for _, c := range existing {
		if !isNew[c.NodeID] {
			byAttr[c.Attribute] = append(byAttr[c.Attribute], c)
		}
	}

	var pairs []ConflictPair
	for _, n := range newClaims {
		if !IsSingleValued(n.Attribute) {
			continue
		}
		want := NormalizeValue(n.Value)
		for _, e := range byAttr[n.Attribute] {
			if NormalizeValue(e.Value) != want {
				pairs = append(pairs, ConflictPair{NewID: n.NodeID, ExistingID: e.NodeID, Attribute: n.Attribute})
			}
		}
	}
	return pairs
}
