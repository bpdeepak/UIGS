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

// ListLinkDecisions returns every answer recorded for a user, in the order they were
// given. A reset replays them into the rebuilt graph.
func (r *PostgresRepository) ListLinkDecisions(ctx context.Context, userID string) ([]shared.LinkDecision, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT source_id, target_id, confirmed FROM link_decisions
		WHERE user_id = $1 ORDER BY created_at`, userID)
	if err != nil {
		return nil, fmt.Errorf("listing link decisions: %w", err)
	}
	defer rows.Close()
	var out []shared.LinkDecision
	for rows.Next() {
		var d shared.LinkDecision
		if err := rows.Scan(&d.SourceID, &d.TargetID, &d.Confirmed); err != nil {
			return nil, fmt.Errorf("scanning link decision: %w", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing link decisions: %w", err)
	}
	return out, nil
}
