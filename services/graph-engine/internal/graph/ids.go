package graph

import (
	"strings"

	"github.com/google/uuid"
)

// idSpace namespaces every id derived here (UUIDv5), so ids from other systems never collide.
var idSpace = uuid.MustParse("9c25bd4b-8aa6-4244-9b76-924dec8bb63f")

// Ids are derived from the event that created a node, not random, so replaying the
// audit log rebuilds the same ids and recorded decisions still point at the right conflict.
func derivedID(parts ...string) string {
	// The NUL separator keeps ("ev", "1name") and ("ev1", "name") apart.
	return uuid.NewSHA1(idSpace, []byte(strings.Join(parts, "\x00"))).String()
}

// CredentialID is the node id of the credential created by an event.
func CredentialID(eventID string) string { return derivedID("credential", eventID) }

// ClaimID is the node id of one attribute's claim from an event.
func ClaimID(eventID, attribute string) string { return derivedID("claim", eventID, attribute) }

// EdgeID is the id of a structural edge between two nodes.
func EdgeID(kind, fromID, toID string) string { return derivedID("edge", kind, fromID, toID) }

// ConflictID is the id of the CONTRADICTS edge between two claims, whichever came first.
func ConflictID(claimA, claimB string) string {
	if claimB < claimA {
		claimA, claimB = claimB, claimA
	}
	return derivedID("conflict", claimA, claimB)
}

// LinkPairID names a pair of credentials the same way whichever one comes first, so
// a suggestion, a confirmation and a rejection all point at the same pair.
func LinkPairID(credentialA, credentialB string) string {
	if credentialB < credentialA {
		credentialA, credentialB = credentialB, credentialA
	}
	return derivedID("link", credentialA, credentialB)
}
