package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/uigs/ingestion/internal/models"
)

const userColumns = `user_id, email, COALESCE(display_name, ''), password_hash`

func scanUser(row pgx.Row) (*models.User, error) {
	var u models.User
	var email, hash *string
	if err := row.Scan(&u.ID, &email, &u.DisplayName, &hash); err != nil {
		return nil, err
	}
	if email != nil {
		u.Email = *email
	}
	if hash != nil {
		u.PasswordHash = *hash
	}
	return &u, nil
}

func normalizeEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

// CreateUser registers a password user.
func (r *PostgresRepository) CreateUser(ctx context.Context, email, passwordHash, displayName string) (*models.User, error) {
	email = normalizeEmail(email)
	u, err := scanUser(r.pool.QueryRow(ctx, `
		INSERT INTO users (username, email, password_hash, display_name)
		VALUES ($1, $1, $2, NULLIF($3, ''))
		RETURNING `+userColumns, email, passwordHash, displayName))
	if isUniqueViolation(err) {
		return nil, ErrEmailTaken
	}
	if err != nil {
		return nil, fmt.Errorf("creating user: %w", err)
	}
	return u, nil
}

// UserByEmail finds a user by email.
func (r *PostgresRepository) UserByEmail(ctx context.Context, email string) (*models.User, error) {
	return r.userWhere(ctx, "email = $1", normalizeEmail(email))
}

// UserByID finds a user by id.
func (r *PostgresRepository) UserByID(ctx context.Context, id string) (*models.User, error) {
	return r.userWhere(ctx, "user_id = $1", id)
}

func (r *PostgresRepository) userWhere(ctx context.Context, where string, arg any) (*models.User, error) {
	u, err := scanUser(r.pool.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE `+where, arg))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("loading user: %w", err)
	}
	return u, nil
}

// UpsertGoogleUser finds the user for a Google subject, links an existing account
// with the same email only when Google says the email is verified, or creates one.
// Linking on an unverified email would let anyone claim someone else's account.
func (r *PostgresRepository) UpsertGoogleUser(ctx context.Context, sub, email string, emailVerified bool, name string) (*models.User, error) {
	email = normalizeEmail(email)
	var out *models.User
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		u, err := scanUser(tx.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE google_sub = $1`, sub))
		if err == nil {
			out = u
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("finding google user: %w", err)
		}

		if emailVerified && email != "" {
			// Registration never verified this email, so whoever set the password may not
			// own it (account pre-hijacking). Google just proved ownership: drop the
			// password and end every existing session so only the owner keeps access.
			u, err := scanUser(tx.QueryRow(ctx, `
				UPDATE users SET google_sub = $1, password_hash = NULL,
				       display_name = COALESCE(display_name, NULLIF($3, ''))
				WHERE email = $2 AND google_sub IS NULL
				RETURNING `+userColumns, sub, email, name))
			if err == nil {
				if _, err := tx.Exec(ctx,
					`UPDATE refresh_tokens SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`,
					u.ID); err != nil {
					return fmt.Errorf("revoking sessions of linked account: %w", err)
				}
				out = u
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("linking google account: %w", err)
			}
		}

		// username must be unique and non-null; the subject is both.
		var emailArg any
		if emailVerified && email != "" {
			emailArg = email
		}
		u, err = scanUser(tx.QueryRow(ctx, `
			INSERT INTO users (username, email, google_sub, display_name)
			VALUES ($1, $2, $3, NULLIF($4, ''))
			RETURNING `+userColumns, "google:"+sub, emailArg, sub, name))
		if isUniqueViolation(err) {
			return ErrEmailTaken
		}
		if err != nil {
			return fmt.Errorf("creating google user: %w", err)
		}
		out = u
		return nil
	})
	return out, err
}

// InsertRefreshToken stores a new refresh token hash.
func (r *PostgresRepository) InsertRefreshToken(ctx context.Context, hash, userID, familyID string, expiresAt time.Time) error {
	if _, err := r.pool.Exec(ctx,
		`INSERT INTO refresh_tokens (token_hash, user_id, family_id, expires_at) VALUES ($1, $2, $3, $4)`,
		hash, userID, familyID, expiresAt); err != nil {
		return fmt.Errorf("storing refresh token: %w", err)
	}
	return nil
}

// rotationGrace lets a token be exchanged again just after its rotation: two tabs, or a
// request whose response was lost, present the same token without anyone stealing it.
const rotationGrace = 30 * time.Second

// RotateRefreshToken revokes oldHash and stores newHash in the same family.
// Presenting a token revoked longer ago than rotationGrace revokes the whole family (reuse detection).
func (r *PostgresRepository) RotateRefreshToken(ctx context.Context, oldHash, newHash string, now, newExpiry time.Time) (userID string, err error) {
	reused := false
	err = pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var familyID string
		var expiresAt time.Time
		var revokedAt *time.Time
		// FOR UPDATE: two concurrent refreshes with one token must not both succeed.
		err := tx.QueryRow(ctx, `
			SELECT user_id, family_id, expires_at, revoked_at FROM refresh_tokens
			WHERE token_hash = $1 FOR UPDATE`, oldHash).Scan(&userID, &familyID, &expiresAt, &revokedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("loading refresh token: %w", err)
		}
		inGrace := false
		if revokedAt != nil && now.Sub(*revokedAt) < rotationGrace {
			// Logout revokes every token in the family, so a live one means this was a rotation.
			if err := tx.QueryRow(ctx, `
				SELECT EXISTS (SELECT 1 FROM refresh_tokens
				WHERE family_id = $1 AND revoked_at IS NULL AND expires_at > $2)`, familyID, now).Scan(&inGrace); err != nil {
				return fmt.Errorf("checking token family: %w", err)
			}
		}
		if revokedAt != nil && !inGrace {
			if _, err := tx.Exec(ctx,
				`UPDATE refresh_tokens SET revoked_at = $2 WHERE family_id = $1 AND revoked_at IS NULL`,
				familyID, now); err != nil {
				return fmt.Errorf("revoking token family: %w", err)
			}
			// Return nil so the revocation commits; BeginFunc rolls back on any error.
			reused = true
			return nil
		}
		if !expiresAt.After(now) {
			return ErrNotFound
		}
		if _, err := tx.Exec(ctx, `UPDATE refresh_tokens SET revoked_at = $2 WHERE token_hash = $1 AND revoked_at IS NULL`, oldHash, now); err != nil {
			return fmt.Errorf("revoking old token: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO refresh_tokens (token_hash, user_id, family_id, expires_at) VALUES ($1, $2, $3, $4)`,
			newHash, userID, familyID, newExpiry); err != nil {
			return fmt.Errorf("storing rotated token: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if reused {
		return "", ErrTokenReused
	}
	return userID, nil
}

// RevokeRefreshToken revokes the token's whole family (logout).
func (r *PostgresRepository) RevokeRefreshToken(ctx context.Context, hash string, now time.Time) error {
	if _, err := r.pool.Exec(ctx, `
		UPDATE refresh_tokens SET revoked_at = $2
		WHERE family_id = (SELECT family_id FROM refresh_tokens WHERE token_hash = $1) AND revoked_at IS NULL`,
		hash, now); err != nil {
		return fmt.Errorf("revoking refresh token: %w", err)
	}
	return nil
}
