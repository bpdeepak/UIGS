package models

import "time"

// SourceType represents the type of identity signal source.
type SourceType string

const (
	SourceTypeVC     SourceType = "VC"
	SourceTypeOIDC   SourceType = "OIDC"
	SourceTypeManual SourceType = "MANUAL"
	// SourceTypeDecision is a user's conflict resolution. Only the graph engine
	// records these (over a signed internal call), never the public ingest API.
	SourceTypeDecision SourceType = "DECISION"
	// SourceTypeReset replaces a user's whole graph with the credentials it carries.
	// Only the signed demo-reset endpoint records these.
	SourceTypeReset SourceType = "RESET"
	// SourceTypeLink is a user's answer to a suggested link between two credentials.
	// Only the graph engine records these, over a signed internal call, and they are
	// the labels the link scorer is retrained on.
	SourceTypeLink SourceType = "LINK"
)

// Reset is the payload of a RESET event. Each credential keeps its own event id
// so graph ids derived from it are the same when the event is replayed. Links
// carries the answers the user has already given, because a rebuild drops the edges
// those answers became: without them the decided pairs come back as suggestions the
// user can never answer again.
type Reset struct {
	Credentials []ResetCredential `json:"credentials"`
	Links       []LinkDecision    `json:"links,omitempty"`
}

// ResetCredential is one credential inside a Reset.
type ResetCredential struct {
	EventID string                 `json:"event_id"`
	Payload map[string]interface{} `json:"payload"`
}

// Decision is the payload of a DECISION event. Claim ids travel with it so the
// graph engine can tell "claims not applied yet" from "conflict no longer exists".
type Decision struct {
	ConflictID       string `json:"conflict_id"`
	ClaimAID         string `json:"claim_a_id"`
	ClaimBID         string `json:"claim_b_id"`
	PreferredClaimID string `json:"preferred_claim_id"`
}

// QueueMessage is the contract between ingestion (publisher) and graph-engine (consumer).
type QueueMessage struct {
	EventID    string                 `json:"event_id"`
	UserID     string                 `json:"user_id"`
	SourceType SourceType             `json:"source_type"`
	Payload    map[string]interface{} `json:"payload"`
	Timestamp  time.Time              `json:"timestamp"`
}
