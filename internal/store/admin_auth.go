package store

import (
	"context"
	"time"
)

func (s *Store) HasAdmin(ctx context.Context) (bool, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_users`).Scan(&count)
	return count > 0, mapErr(err)
}

func (s *Store) CreateAdmin(ctx context.Context, username, passwordHash string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO admin_users (username, password_hash) VALUES (?, ?)`, username, passwordHash)
	return mapErr(err)
}

func (s *Store) GetAdminPasswordHash(ctx context.Context, username string) (string, error) {
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM admin_users WHERE username = ?`, username).Scan(&hash)
	return hash, mapErr(err)
}

func (s *Store) UpdateAdminPassword(ctx context.Context, username, passwordHash string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE admin_users SET password_hash = ?, updated_at = CURRENT_TIMESTAMP WHERE username = ?`, passwordHash, username)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM admin_sessions WHERE username = ?`, username); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit())
}

func (s *Store) CreateSession(ctx context.Context, tokenHash, username string, expiresAt time.Time) error {
	_, _ = s.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE expires_at <= ?`, time.Now().UTC())
	_, err := s.db.ExecContext(ctx, `INSERT INTO admin_sessions (token_hash, username, expires_at) VALUES (?, ?, ?)`, tokenHash, username, expiresAt.UTC())
	return mapErr(err)
}

func (s *Store) GetSession(ctx context.Context, tokenHash string) (string, error) {
	var username string
	var expiresAt time.Time
	err := s.db.QueryRowContext(ctx, `SELECT username, expires_at FROM admin_sessions WHERE token_hash = ?`, tokenHash).Scan(&username, &expiresAt)
	if err != nil {
		return "", mapErr(err)
	}
	if time.Now().UTC().After(expiresAt) {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE token_hash = ?`, tokenHash)
		return "", ErrNotFound
	}
	return username, nil
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE token_hash = ?`, tokenHash)
	return mapErr(err)
}
