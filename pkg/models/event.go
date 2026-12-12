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
)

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
