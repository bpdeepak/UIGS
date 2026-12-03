package models

import "time"

// SourceType represents the type of identity signal source.
type SourceType string

const (
	SourceTypeVC     SourceType = "VC"
	SourceTypeOIDC   SourceType = "OIDC"
	SourceTypeManual SourceType = "MANUAL"
)

// QueueMessage is the contract between ingestion (publisher) and graph-engine (consumer).
type QueueMessage struct {
	EventID    string                 `json:"event_id"`
	UserID     string                 `json:"user_id"`
	SourceType SourceType             `json:"source_type"`
	Payload    map[string]interface{} `json:"payload"`
	Timestamp  time.Time              `json:"timestamp"`
}
