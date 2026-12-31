package auth

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"time"
)

// SessionCookie is the name of the web UI session cookie.
const SessionCookie = "brassy_session"

// Session is a web UI login. The cookie holds a random token; the database stores only its
// SHA-256, so a copy of the database cannot be used to log in.
type Session struct {
	ID         int64
	UserID     int64
	CreatedAt  time.Time
	LastSeenAt time.Time
	// ExpiresAt is when the session ends unless it is used again: the earlier of the idle
	// timeout after LastSeenAt and the absolute lifetime after CreatedAt.
	ExpiresAt time.Time
	UserAgent string
	IP        string
}

const sessionCols = `s.id, s.user_id, s.created_at, s.last_seen_at, s.expires_at, s.user_agent, s.ip`

func (s *Service) scanSession(sc interface{ Scan(...any) error }, extra ...any) (Session, error) {
	var sess Session
	var created, seen, expires int64
	err := sc.Scan(
		append([]any{&sess.ID, &sess.UserID, &created, &seen, &expires, &sess.UserAgent, &sess.IP}, extra...)...)
	sess.CreatedAt = time.Unix(created, 0)
	sess.seen(time.Unix(seen, 0), time.Unix(expires, 0))
	return sess, err
}

// seen sets LastSeenAt and the ExpiresAt that follows from it and the absolute deadline.
func (sess *Session) seen(at, deadline time.Time) {
	sess.LastSeenAt = at
	sess.ExpiresAt = at.Add(SessionIdleTimeout)
	if deadline.Before(sess.ExpiresAt) {
		sess.ExpiresAt = deadline
	}
}

// Login starts a session for u and returns the token for the cookie.
func (s *Service) Login(ctx context.Context, u User, userAgent, ip string) (string, Session, error) {
	token := base64.RawURLEncoding.EncodeToString(randomBytes(32))
	now := s.now().Unix()
	sess := Session{UserID: u.ID, CreatedAt: time.Unix(now, 0), UserAgent: truncate(userAgent, 512), IP: ip}
	expires := sess.CreatedAt.Add(SessionMaxAge)
	sess.seen(sess.CreatedAt, expires)
	err := s.db.W.QueryRowContext(ctx, `INSERT INTO login_session(token_hash, user_id, created_at, last_seen_at, expires_at, user_agent, ip)
		VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`, hashToken(token), u.ID, now, now, expires.Unix(), sess.UserAgent, ip).
		Scan(&sess.ID)
	if err != nil {
		return "", Session{}, err
	}
	return token, sess, nil
}

// SessionUser returns the session for token and its user. An unknown, idle or expired token
// returns ErrNotFound. Use is recorded at most once an hour, so ordinary requests do not each
// write to the database.
func (s *Service) SessionUser(ctx context.Context, token string) (User, Session, error) {
	now := s.now()
	var u User
	var created, changed int64
	sess, err := s.scanSession(s.db.R.QueryRowContext(ctx, `SELECT `+sessionCols+`,
			u.username, u.is_admin, u.created_at, u.password_changed_at
		FROM login_session s JOIN user u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > ? AND s.last_seen_at > ?`,
		hashToken(token), now.Unix(), now.Add(-SessionIdleTimeout).Unix()),
		&u.Username, &u.IsAdmin, &created, &changed)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, Session{}, ErrNotFound
	}
	if err != nil {
		return User{}, Session{}, err
	}
	u.ID, u.CreatedAt, u.PasswordChangedAt = sess.UserID, time.Unix(created, 0), time.Unix(changed, 0)
	if now.Sub(sess.LastSeenAt) >= touchInterval {
		_, _ = s.db.W.ExecContext(ctx, `UPDATE login_session SET last_seen_at = ? WHERE id = ?`, now.Unix(), sess.ID)
		sess.seen(time.Unix(now.Unix(), 0), sess.CreatedAt.Add(SessionMaxAge))
	}
	return u, sess, nil
}

// Logout ends the session for token. An unknown token is not an error.
func (s *Service) Logout(ctx context.Context, token string) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM login_session WHERE token_hash = ?`, hashToken(token))
	if err != nil {
		return err
	}
	s.revoked()
	return nil
}

// Sessions lists the user's sessions that have not expired, most recently used first.
func (s *Service) Sessions(ctx context.Context, userID int64) ([]Session, error) {
	now := s.now()
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+sessionCols+` FROM login_session s
		WHERE s.user_id = ? AND s.expires_at > ? AND s.last_seen_at > ? ORDER BY s.last_seen_at DESC, s.id DESC`,
		userID, now.Unix(), now.Add(-SessionIdleTimeout).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		sess, err := s.scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

// DeleteSession ends one of the user's sessions.
func (s *Service) DeleteSession(ctx context.Context, userID, id int64) error {
	if err := deleteOwned(ctx, s, "login_session", userID, id); err != nil {
		return err
	}
	s.revoked()
	return nil
}

// DeleteExpiredSessions removes idle and expired sessions and returns how many there were.
func (s *Service) DeleteExpiredSessions(ctx context.Context) (int64, error) {
	now := s.now()
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM login_session WHERE expires_at <= ? OR last_seen_at <= ?`,
		now.Unix(), now.Add(-SessionIdleTimeout).Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
