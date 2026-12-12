package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// User is the account. Rydr has exactly one, created on first start.
type User struct {
	ID           int64
	Username     string
	PasswordHash string
}

// HasUser reports whether the account exists yet.
func (s *Store) HasUser(ctx context.Context) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&n)
	return n > 0, err
}

// CreateUser creates the account; it fails if one exists already.
func (s *Store) CreateUser(ctx context.Context, username, hash string) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&n); err != nil {
		return 0, err
	}
	if n > 0 {
		return 0, errors.New("an account exists already")
	}
	res, err := tx.ExecContext(ctx, "INSERT INTO users(username, password_hash, created_at) VALUES(?, ?, ?)", username, hash, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	return id, tx.Commit()
}

// UserByName looks up the account by name.
func (s *Store) UserByName(ctx context.Context, username string) (*User, error) {
	u := &User{}
	err := s.DB.QueryRowContext(ctx, "SELECT id, username, password_hash FROM users WHERE username = ?", username).
		Scan(&u.ID, &u.Username, &u.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

// FirstUser returns the account (there is only one).
func (s *Store) FirstUser(ctx context.Context) (*User, error) {
	u := &User{}
	err := s.DB.QueryRowContext(ctx, "SELECT id, username, password_hash FROM users ORDER BY id LIMIT 1").
		Scan(&u.ID, &u.Username, &u.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

// SetPassword replaces the password hash and ends all sessions.
func (s *Store) SetPassword(ctx context.Context, userID int64, hash string) error {
	if _, err := s.DB.ExecContext(ctx, "UPDATE users SET password_hash = ? WHERE id = ?", hash, userID); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", userID)
	return err
}

// CreateSession stores a session by the hash of its token.
func (s *Store) CreateSession(ctx context.Context, tokenHash []byte, userID int64, expires time.Time, userAgent string) error {
	_, err := s.DB.ExecContext(ctx, "INSERT INTO sessions(token_hash, user_id, created_at, expires_at, user_agent) VALUES(?,?,?,?,?)",
		tokenHash, userID, time.Now().Unix(), expires.Unix(), userAgent)
	return err
}

// SessionUser returns the user of a valid session.
func (s *Store) SessionUser(ctx context.Context, tokenHash []byte) (*User, error) {
	u := &User{}
	err := s.DB.QueryRowContext(ctx, `SELECT u.id, u.username, u.password_hash FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > ?`, tokenHash, time.Now().Unix()).Scan(&u.ID, &u.Username, &u.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

// DeleteSession ends a session.
func (s *Store) DeleteSession(ctx context.Context, tokenHash []byte) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", tokenHash)
	return err
}

// PruneSessions removes expired sessions.
func (s *Store) PruneSessions(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= ?", time.Now().Unix())
	return err
}
