package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"lifeos/internal/auth"
)

func (r *Repository) CreateInitialAccount(
	ctx context.Context,
	username, normalizedUsername, passwordHash string,
) (auth.Account, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return auth.Account{}, err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `LOCK TABLE user_accounts IN EXCLUSIVE MODE`); err != nil {
		return auth.Account{}, err
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM user_accounts)`).Scan(&exists); err != nil {
		return auth.Account{}, err
	}
	if exists {
		return auth.Account{}, auth.ErrAlreadyInitialized
	}

	var account auth.Account
	err = tx.QueryRowContext(ctx, `
		INSERT INTO user_accounts (username, username_normalized, password_hash)
		VALUES ($1, $2, $3)
		RETURNING id, username
	`, username, normalizedUsername, passwordHash).Scan(&account.ID, &account.Username)
	if err != nil {
		return auth.Account{}, accountError(err)
	}

	result, err := tx.ExecContext(ctx, `
		UPDATE players
		SET user_id = $1, display_name = $2, updated_at = now()
		WHERE is_default AND user_id IS NULL
	`, account.ID, username)
	if err != nil {
		return auth.Account{}, err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return auth.Account{}, err
	}
	if updated == 0 {
		var playerID int64
		if err := tx.QueryRowContext(ctx, `
			SELECT create_player_for_account($1, $2, 'Asia/Kolkata')
		`, account.ID, username).Scan(&playerID); err != nil {
			return auth.Account{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return auth.Account{}, accountError(err)
	}
	return account, nil
}

func (r *Repository) CreateAccount(
	ctx context.Context,
	username, normalizedUsername, passwordHash, timezone string,
) (auth.Account, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return auth.Account{}, err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `LOCK TABLE user_accounts IN EXCLUSIVE MODE`); err != nil {
		return auth.Account{}, err
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM user_accounts)`).Scan(&exists); err != nil {
		return auth.Account{}, err
	}
	if !exists {
		return auth.Account{}, auth.ErrNoAccounts
	}

	var account auth.Account
	err = tx.QueryRowContext(ctx, `
		INSERT INTO user_accounts (username, username_normalized, password_hash)
		VALUES ($1, $2, $3)
		RETURNING id, username
	`, username, normalizedUsername, passwordHash).Scan(&account.ID, &account.Username)
	if err != nil {
		return auth.Account{}, accountError(err)
	}
	var playerID int64
	if err := tx.QueryRowContext(ctx, `
		SELECT create_player_for_account($1, $2, $3)
	`, account.ID, username, timezone).Scan(&playerID); err != nil {
		return auth.Account{}, err
	}
	if err := tx.Commit(); err != nil {
		return auth.Account{}, accountError(err)
	}
	return account, nil
}

func (r *Repository) AccountByUsername(
	ctx context.Context,
	normalizedUsername string,
) (auth.Account, string, error) {
	var account auth.Account
	var passwordHash string
	err := r.db.QueryRowContext(ctx, `
		SELECT id, username, password_hash
		FROM user_accounts
		WHERE username_normalized = $1
	`, normalizedUsername).Scan(&account.ID, &account.Username, &passwordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.Account{}, "", auth.ErrNotFound
	}
	return account, passwordHash, err
}

func (r *Repository) CreateSession(
	ctx context.Context,
	userID int64,
	tokenHash []byte,
	csrfToken string,
	expiresAt time.Time,
) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM auth_sessions WHERE expires_at <= now()`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO auth_sessions (token_hash, user_id, csrf_token, expires_at)
		VALUES ($1, $2, $3, $4)
	`, tokenHash, userID, csrfToken, expiresAt); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repository) FindSession(ctx context.Context, tokenHash []byte) (auth.SessionRecord, error) {
	var session auth.SessionRecord
	err := r.db.QueryRowContext(ctx, `
		SELECT s.user_id, u.username, s.csrf_token, s.expires_at
		FROM auth_sessions s
		JOIN user_accounts u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.expires_at > now()
	`, tokenHash).Scan(
		&session.AccountID,
		&session.Username,
		&session.CSRFToken,
		&session.ExpiresAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.SessionRecord{}, auth.ErrInvalidSession
	}
	return session, err
}

func (r *Repository) DeleteSession(ctx context.Context, tokenHash []byte) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM auth_sessions WHERE token_hash = $1`, tokenHash)
	return err
}

func accountError(err error) error {
	var postgresError *pgconn.PgError
	if errors.As(err, &postgresError) && postgresError.Code == "23505" {
		return auth.ErrUsernameTaken
	}
	return fmt.Errorf("create account: %w", err)
}
