// Package models defines data structures for the ingestion service.
package models

import (
	"encoding/json"
	"time"

	shared "github.com/uigs/pkg/models"
)

// IngestionEvent represents an ingested identity signal.
type IngestionEvent struct {
	EventID    string            `json:"event_id" db:"event_id"`
	UserID     string            `json:"user_id" db:"user_id"`
	SourceType shared.SourceType `json:"source_type" db:"source_type"`
	RawPayload []byte            `json:"raw_payload" db:"raw_payload"`
	Checksum   string            `json:"checksum" db:"checksum"`
	CreatedAt  time.Time         `json:"created_at" db:"created_at"`
}

// MarshalJSON sends the payload as the JSON it is; a plain []byte would be base64.
func (e IngestionEvent) MarshalJSON() ([]byte, error) {
	type event IngestionEvent // drops this method, so Marshal below doesn't recurse
	return json.Marshal(struct {
		event
		RawPayload json.RawMessage `json:"raw_payload"`
	}{event(e), json.RawMessage(e.RawPayload)})
}

// IngestionRequest represents the incoming request for credential ingestion.
type IngestionRequest struct {
	// SourceType indicates the type of credential (VC, OIDC, MANUAL)
	SourceType shared.SourceType `json:"source_type" binding:"required,oneof=VC OIDC MANUAL"`

	// Payload contains the credential data
	Payload map[string]interface{} `json:"payload" binding:"required"`
}

// IngestionResponse represents the response after successful ingestion.
type IngestionResponse struct {
	EventID   string    `json:"event_id"`
	Status    string    `json:"status"`
	Message   string    `json:"message,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// User is an account. PasswordHash is empty for Google-only and demo accounts.
type User struct {
	ID           string `json:"user_id"`
	Email        string `json:"email,omitempty"`
	DisplayName  string `json:"display_name,omitempty"`
	PasswordHash string `json:"-"`
}
