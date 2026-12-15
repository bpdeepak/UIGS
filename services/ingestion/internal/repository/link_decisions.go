package repository

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/uigs/ingestion/internal/models"
	shared "github.com/uigs/pkg/models"
)

// CreateLinkDecision stores a LINK event, its decision row and its outbox row in one
// transaction. A second answer for the same pair rolls back with ErrAlreadyDecided.
func (r *PostgresRepository) CreateLinkDecision(ctx context.Context, event *models.IngestionEvent, d shared.LinkDecision, message []byte) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO ingestion_events (event_id, user_id, source_type, raw_payload, checksum, created_at)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			event.EventID, event.UserID, event.SourceType, event.RawPayload, event.Checksum, event.CreatedAt,
		); err != nil {
			if isForeignKeyViolation(err) {
				return ErrUnknownUser
			}
			return fmt.Errorf("inserting link decision event: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO link_decisions (user_id, source_id, target_id, confirmed, event_id, created_at)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			event.UserID, d.SourceID, d.TargetID, d.Confirmed, event.EventID, event.CreatedAt,
		); err != nil {
			if isUniqueViolation(err) {
				return ErrAlreadyDecided
			}
			return fmt.Errorf("inserting link decision: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO outbox (event_id, payload) VALUES ($1, $2)`, event.EventID, message,
		); err != nil {
			return fmt.Errorf("inserting outbox row: %w", err)
		}
		return nil
	})
}
