package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/uigs/ingestion/internal/models"
	shared "github.com/uigs/pkg/models"
)

var (
	// ErrAlreadyDecided means the conflict already has a recorded decision.
	ErrAlreadyDecided = errors.New("conflict already decided")
	// ErrUnknownUser means the user id does not exist.
	ErrUnknownUser = errors.New("unknown user")
)

// CreateDecision stores a DECISION event, its decision row and its outbox row in
// one transaction. A second decision for the same conflict rolls back with ErrAlreadyDecided.
func (r *PostgresRepository) CreateDecision(ctx context.Context, event *models.IngestionEvent, d shared.Decision, message []byte) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO ingestion_events (event_id, user_id, source_type, raw_payload, checksum, created_at)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			event.EventID, event.UserID, event.SourceType, event.RawPayload, event.Checksum, event.CreatedAt,
		); err != nil {
			if isForeignKeyViolation(err) {
				return ErrUnknownUser
			}
			return fmt.Errorf("inserting decision event: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO conflict_decisions (user_id, conflict_id, preferred_claim_id, event_id, created_at)
			VALUES ($1, $2, $3, $4, $5)`,
			event.UserID, d.ConflictID, d.PreferredClaimID, event.EventID, event.CreatedAt,
		); err != nil {
			if isUniqueViolation(err) {
				return ErrAlreadyDecided
			}
			return fmt.Errorf("inserting decision: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO outbox (event_id, payload) VALUES ($1, $2)`, event.EventID, message,
		); err != nil {
			return fmt.Errorf("inserting outbox row: %w", err)
		}
		return nil
	})
}

func isForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}
