// Package repository provides database access for the ingestion service.
package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/uigs/ingestion/internal/models"
)

var (
	// ErrNotFound means the row does not exist or belongs to another user.
	ErrNotFound = errors.New("not found")
	// ErrEmailTaken means a user with that email already exists.
	ErrEmailTaken = errors.New("email already registered")
	// ErrTokenReused means a revoked refresh token was presented: likely theft.
	ErrTokenReused = errors.New("refresh token reuse detected")
)

// PostgresRepository is the ingestion service's only access to Postgres.
type PostgresRepository struct {
	pool *pgxpool.Pool
}

// NewPostgresRepository opens a small pool sized for hosted free tiers.
func NewPostgresRepository(ctx context.Context, connString string) (*PostgresRepository, error) {
	config, err := pgxpool.ParseConfig(connString)
	if err != nil {
		return nil, fmt.Errorf("parsing connection string: %w", err)
	}
	// MinConns 0 and a short idle time let serverless Postgres (Neon) scale to zero.
	config.MaxConns = 4
	config.MinConns = 0
	config.MaxConnLifetime = time.Hour
	config.MaxConnIdleTime = time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("creating connection pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("pinging database: %w", err)
	}
	return &PostgresRepository{pool: pool}, nil
}

// Ping reports whether the database is reachable.
func (r *PostgresRepository) Ping(ctx context.Context) error { return r.pool.Ping(ctx) }

// Close closes the connection pool.
func (r *PostgresRepository) Close() { r.pool.Close() }

// CreateEventWithOutbox stores the event and its queue message atomically, so an
// event is never stored without eventually being published (transactional outbox).
func (r *PostgresRepository) CreateEventWithOutbox(ctx context.Context, event *models.IngestionEvent, message []byte) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO ingestion_events (event_id, user_id, source_type, raw_payload, checksum, created_at)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			event.EventID, event.UserID, event.SourceType, event.RawPayload, event.Checksum, event.CreatedAt,
		); err != nil {
			return fmt.Errorf("inserting event: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO outbox (event_id, payload) VALUES ($1, $2)`, event.EventID, message,
		); err != nil {
			return fmt.Errorf("inserting outbox row: %w", err)
		}
		return nil
	})
}

const eventColumns = `event_id, user_id, source_type, raw_payload, checksum, created_at`

func scanEvent(row pgx.Row) (*models.IngestionEvent, error) {
	var e models.IngestionEvent
	if err := row.Scan(&e.EventID, &e.UserID, &e.SourceType, &e.RawPayload, &e.Checksum, &e.CreatedAt); err != nil {
		return nil, err
	}
	return &e, nil
}

// GetEventByID returns one of the user's events; another user's event is ErrNotFound.
func (r *PostgresRepository) GetEventByID(ctx context.Context, userID, eventID string) (*models.IngestionEvent, error) {
	e, err := scanEvent(r.pool.QueryRow(ctx,
		`SELECT `+eventColumns+` FROM ingestion_events WHERE event_id = $1 AND user_id = $2`, eventID, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("getting event: %w", err)
	}
	return e, nil
}

// GetEventsByUser returns the user's most recent events.
func (r *PostgresRepository) GetEventsByUser(ctx context.Context, userID string, limit int) ([]models.IngestionEvent, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+eventColumns+` FROM ingestion_events WHERE user_id = $1 ORDER BY created_at DESC LIMIT $2`,
		userID, limit)
	if err != nil {
		return nil, fmt.Errorf("querying events: %w", err)
	}
	defer rows.Close()

	events := []models.IngestionEvent{}
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning event: %w", err)
		}
		events = append(events, *e)
	}
	return events, rows.Err()
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
