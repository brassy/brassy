package auth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/alexedwards/scs/v2"

	"github.com/tallica/music-server/internal/store"
)

// SessionCookie is the name of the web UI session cookie.
const SessionCookie = "musicd_session"

// Keys in the SCS session data.
const (
	keyUserID    = "user_id"
	keyUserAgent = "user_agent"
	keyIP        = "ip"
)

// newSessionManager returns the SCS manager for web UI sessions, stored in login_session.
// Cookie.Secure is left to the HTTP layer, which knows whether the request came over HTTPS.
func newSessionManager(st *sessionStore) *scs.SessionManager {
	sm := scs.New()
	sm.Store = st
	sm.Codec = st.codec
	sm.Lifetime = SessionMaxAge
	sm.IdleTimeout = SessionIdleTimeout
	sm.HashTokenInStore = true
	sm.Cookie.Name = SessionCookie
	sm.Cookie.HttpOnly = true
	sm.Cookie.SameSite = http.SameSiteLaxMode
	sm.Cookie.Path = "/"
	sm.Cookie.Persist = true
	return sm
}

// SessionManager returns the SCS manager. The HTTP layer wraps handlers in its LoadAndSave.
func (s *Service) SessionManager() *scs.SessionManager { return s.sessions }

// Session describes a web UI login for the session list. ID is the start of the stored token
// hash, enough to name the session without revealing anything that could be used to log in.
type Session struct {
	ID         string    `json:"id"`
	UserID     int64     `json:"user_id"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	UserAgent  string    `json:"user_agent,omitempty"`
	IP         string    `json:"ip,omitempty"`
}

const sessionIDLen = 16

// Login starts a session for u in the request context ctx (from LoadAndSave). It always issues
// a new token, so a token planted before login is never promoted to a logged-in session.
func (s *Service) Login(ctx context.Context, u User, userAgent, ip string) error {
	if err := s.sessions.RenewToken(ctx); err != nil {
		return err
	}
	s.sessions.Put(ctx, keyUserID, u.ID)
	s.sessions.Put(ctx, keyUserAgent, truncate(userAgent, 512))
	s.sessions.Put(ctx, keyIP, ip)
	return nil
}

// Logout ends the session in ctx.
func (s *Service) Logout(ctx context.Context) error { return s.sessions.Destroy(ctx) }

// SessionUser returns the user logged in by the session in ctx, or ErrNotFound.
func (s *Service) SessionUser(ctx context.Context) (User, error) {
	id := s.sessions.GetInt64(ctx, keyUserID)
	if id == 0 {
		return User{}, ErrNotFound
	}
	return s.User(ctx, id)
}

// CurrentSessionID returns the ID (as in Sessions) of the session in ctx, or "".
func (s *Service) CurrentSessionID(ctx context.Context) string {
	tok := s.sessions.Token(ctx)
	if tok == "" {
		return ""
	}
	return storeKey(tok)[:sessionIDLen]
}

// Sessions lists the user's sessions that have not expired, most recently used first.
func (s *Service) Sessions(ctx context.Context, userID int64) ([]Session, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT token_hash, data, expiry, created_at, last_seen_at
		FROM login_session WHERE user_id = ? AND expiry > ? ORDER BY last_seen_at DESC`, userID, s.now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var key string
		var data []byte
		var expiry, created, seen int64
		if err := rows.Scan(&key, &data, &expiry, &created, &seen); err != nil {
			return nil, err
		}
		sess := Session{ID: key[:sessionIDLen], UserID: userID, CreatedAt: time.Unix(created, 0),
			LastSeenAt: time.Unix(seen, 0), ExpiresAt: time.Unix(expiry, 0)}
		if _, values, err := s.sessionStore.codec.Decode(data); err == nil {
			sess.UserAgent, _ = values[keyUserAgent].(string)
			sess.IP, _ = values[keyIP].(string)
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

// DeleteSessionByID ends the user's session with the given ID (from Sessions).
func (s *Service) DeleteSessionByID(ctx context.Context, userID int64, id string) error {
	if len(id) != sessionIDLen || strings.Trim(id, base64URLChars) != "" {
		return ErrNotFound
	}
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM login_session WHERE user_id = ? AND substr(token_hash, 1, ?) = ?`,
		userID, sessionIDLen, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteUserSessions ends every session of the user except keepID (a session ID; "" keeps none).
func (s *Service) DeleteUserSessions(ctx context.Context, userID int64, keepID string) error {
	return deleteUserSessions(ctx, s.db.W, userID, keepID)
}

func deleteUserSessions(ctx context.Context, q interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, userID int64, keepID string) error {
	_, err := q.ExecContext(ctx, `DELETE FROM login_session WHERE user_id = ? AND substr(token_hash, 1, ?) != ?`,
		userID, sessionIDLen, keepID)
	return err
}

// DeleteExpiredSessions removes expired sessions and returns how many there were.
func (s *Service) DeleteExpiredSessions(ctx context.Context) (int64, error) {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM login_session WHERE expiry <= ?`, s.now().Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

const base64URLChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

// storeKey is the key SCS uses for a token when HashTokenInStore is set.
func storeKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// sessionStore is an scs.CtxStore on the login_session table. SCS hands it the SHA-256 of each
// token (HashTokenInStore), never the token itself. The user ID is copied out of the session data
// into its own column, so a user's sessions can be listed and ended together.
type sessionStore struct {
	db    *store.DB
	codec scs.Codec
	now   func() time.Time
}

var _ scs.CtxStore = (*sessionStore)(nil)

func (st *sessionStore) FindCtx(ctx context.Context, key string) ([]byte, bool, error) {
	var data []byte
	err := st.db.R.QueryRowContext(ctx, `SELECT data FROM login_session WHERE token_hash = ? AND expiry > ?`,
		key, st.now().Unix()).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return data, err == nil, err
}

// CommitCtx saves a session. With an idle timeout SCS commits on every request; the row is only
// rewritten when the data changed or the expiry moved by at least touchInterval, so ordinary
// requests do not each cost a database write.
func (st *sessionStore) CommitCtx(ctx context.Context, key string, data []byte, expiry time.Time) error {
	var userID sql.NullInt64
	if _, values, err := st.codec.Decode(data); err == nil {
		if id, ok := values[keyUserID].(int64); ok {
			userID = sql.NullInt64{Int64: id, Valid: true}
		}
	}
	now := st.now().Unix()
	_, err := st.db.W.ExecContext(ctx, `INSERT INTO login_session(token_hash, user_id, data, expiry, created_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(token_hash) DO UPDATE SET user_id = excluded.user_id, data = excluded.data,
			expiry = excluded.expiry, last_seen_at = excluded.last_seen_at
		WHERE login_session.data != excluded.data OR excluded.expiry - login_session.expiry >= ?`,
		key, userID, data, expiry.Unix(), now, now, int64(touchInterval/time.Second))
	return err
}

func (st *sessionStore) DeleteCtx(ctx context.Context, key string) error {
	_, err := st.db.W.ExecContext(ctx, `DELETE FROM login_session WHERE token_hash = ?`, key)
	return err
}

func (st *sessionStore) Find(key string) ([]byte, bool, error) {
	return st.FindCtx(context.Background(), key)
}

func (st *sessionStore) Commit(key string, data []byte, expiry time.Time) error {
	return st.CommitCtx(context.Background(), key, data, expiry)
}

func (st *sessionStore) Delete(key string) error { return st.DeleteCtx(context.Background(), key) }
