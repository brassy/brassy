package auth

import (
	"context"
	"database/sql"
	"encoding/base64"
	"strings"
	"time"
)

// TokenPrefix starts every API token, so leaked tokens are easy to find with secret scanners.
const TokenPrefix = "brassy_"

// Token is an API token. The secret itself is never stored, only its SHA-256.
type Token struct {
	ID         int64
	UserID     int64
	Name       string
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

// IsToken reports whether s looks like an API token.
func IsToken(s string) bool { return strings.HasPrefix(s, TokenPrefix) }

// CreateToken creates an API token for the user and returns the secret, which is shown once.
func (s *Service) CreateToken(ctx context.Context, userID int64, name string) (string, Token, error) {
	name, err := checkName(name)
	if err != nil {
		return "", Token{}, err
	}
	secret := TokenPrefix + base64.RawURLEncoding.EncodeToString(randomBytes(32))
	now := s.now().Unix()
	t := Token{UserID: userID, Name: name, CreatedAt: time.Unix(now, 0)}
	err = s.db.W.QueryRowContext(ctx, `INSERT INTO api_token(token_hash, user_id, name, created_at)
		VALUES (?, ?, ?, ?) RETURNING id`, hashToken(secret), userID, name, now).Scan(&t.ID)
	if err != nil {
		return "", Token{}, err
	}
	return secret, t, nil
}

// TokenUser returns the token for secret and its user. An unknown secret, or one without
// TokenPrefix, returns ErrNotFound. Use is recorded at most once an hour.
func (s *Service) TokenUser(ctx context.Context, secret string) (User, Token, error) {
	if !IsToken(secret) {
		return User{}, Token{}, ErrNotFound
	}
	t := Token{}
	var created int64
	var used sql.NullInt64
	u, err := scanUser(
		s.db.R.QueryRowContext(ctx, `SELECT u.id, u.username, u.is_admin, u.created_at, u.password_changed_at,
			t.id, t.name, t.created_at, t.last_used_at
		FROM api_token t JOIN user u ON u.id = t.user_id WHERE t.token_hash = ?`, hashToken(secret)),
		&t.ID,
		&t.Name,
		&created,
		&used,
	)
	if err != nil {
		return User{}, Token{}, err
	}
	t.UserID, t.CreatedAt = u.ID, time.Unix(created, 0)
	now := s.now()
	if !used.Valid || now.Sub(time.Unix(used.Int64, 0)) >= touchInterval {
		used = sql.NullInt64{Int64: now.Unix(), Valid: true}
		_, _ = s.db.W.ExecContext(ctx, `UPDATE api_token SET last_used_at = ? WHERE id = ?`, used.Int64, t.ID)
	}
	t.LastUsedAt = unixOrNil(used)
	return u, t, nil
}

// Tokens lists the user's API tokens, newest first.
func (s *Service) Tokens(ctx context.Context, userID int64) ([]Token, error) {
	return listOwned(
		ctx,
		s,
		"api_token",
		userID,
		func(id int64, name string, created time.Time, used *time.Time) Token {
			return Token{ID: id, UserID: userID, Name: name, CreatedAt: created, LastUsedAt: used}
		},
	)
}

// DeleteToken revokes one of the user's API tokens.
func (s *Service) DeleteToken(ctx context.Context, userID, id int64) error {
	if err := deleteOwned(ctx, s, "api_token", userID, id); err != nil {
		return err
	}
	s.revoked()
	return nil
}

// listOwned lists the user's rows of table, a credential table with name, created_at and
// last_used_at columns, newest first.
func listOwned[T any](
	ctx context.Context, s *Service, table string, userID int64,
	mk func(id int64, name string, created time.Time, used *time.Time) T,
) ([]T, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT id, name, created_at, last_used_at FROM `+table+`
		WHERE user_id = ? ORDER BY created_at DESC, id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		var id, created int64
		var name string
		var used sql.NullInt64
		if err := rows.Scan(&id, &name, &created, &used); err != nil {
			return nil, err
		}
		out = append(out, mk(id, name, time.Unix(created, 0), unixOrNil(used)))
	}
	return out, rows.Err()
}

// deleteOwned deletes the row id of table if it belongs to userID. table is a constant.
func deleteOwned(ctx context.Context, s *Service, table string, userID, id int64) error {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM `+table+` WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
