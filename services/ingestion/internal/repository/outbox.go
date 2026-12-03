package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// PublishFunc publishes one outbox payload and returns only once the broker has confirmed it.
type PublishFunc func(ctx context.Context, payload []byte) error

// PublishPending publishes up to limit unpublished outbox rows in id order.
// Rows are locked with SKIP LOCKED, so several relays can run without publishing
// a row twice. It stops at the first publish failure, records it on that row,
// commits the progress so far, and returns that failure.
func (r *PostgresRepository) PublishPending(ctx context.Context, limit int, publish PublishFunc) (published int, err error) {
	var publishErr error
	err = pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, payload FROM outbox
			WHERE published_at IS NULL
			ORDER BY id
			LIMIT $1
			FOR UPDATE SKIP LOCKED`, limit)
		if err != nil {
			return fmt.Errorf("selecting outbox rows: %w", err)
		}
		type row struct {
			id      int64
			payload []byte
		}
		var batch []row
		for rows.Next() {
			var rw row
			if err := rows.Scan(&rw.id, &rw.payload); err != nil {
				rows.Close()
				return fmt.Errorf("scanning outbox row: %w", err)
			}
			batch = append(batch, rw)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("reading outbox rows: %w", err)
		}

		for _, rw := range batch {
			if pubErr := publish(ctx, rw.payload); pubErr != nil {
				if _, err := tx.Exec(ctx,
					`UPDATE outbox SET attempts = attempts + 1, last_error = $2 WHERE id = $1`,
					rw.id, pubErr.Error()); err != nil {
					return fmt.Errorf("recording publish failure: %w", err)
				}
				// Commit progress plus the failure note (BeginFunc would roll back on error).
				publishErr = pubErr
				return nil
			}
			if _, err := tx.Exec(ctx,
				`UPDATE outbox SET published_at = $2, attempts = attempts + 1, last_error = NULL WHERE id = $1`,
				rw.id, time.Now().UTC()); err != nil {
				return fmt.Errorf("marking row published: %w", err)
			}
			published++
		}
		return nil
	})
	if err != nil {
		return published, err
	}
	if publishErr != nil {
		return published, fmt.Errorf("publishing outbox row: %w", publishErr)
	}
	return published, nil
}

// PendingOutbox counts rows still waiting to be published.
func (r *PostgresRepository) PendingOutbox(ctx context.Context) (int, error) {
	var n int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM outbox WHERE published_at IS NULL`).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting outbox: %w", err)
	}
	return n, nil
}

// EnqueueReplay re-adds stored events to the outbox so the graph can be rebuilt.
// An empty userID replays every user. The graph engine ignores events it already
// applied, so to rebuild from scratch the Neo4j database must be wiped first.
func (r *PostgresRepository) EnqueueReplay(ctx context.Context, userID string) (int64, error) {
	tag, err := r.pool.Exec(ctx, `
		INSERT INTO outbox (event_id, payload)
		SELECT event_id, jsonb_build_object(
			'event_id', event_id,
			'user_id', user_id,
			'source_type', source_type,
			'payload', raw_payload,
			'timestamp', to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'))
		FROM ingestion_events
		WHERE $1 = '' OR user_id::text = $1
		ORDER BY created_at`, userID)
	if err != nil {
		return 0, fmt.Errorf("enqueueing replay: %w", err)
	}
	return tag.RowsAffected(), nil
}
