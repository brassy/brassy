package auth

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/gob"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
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
// Its Cookie settings are not used: Service.LoadAndSave writes the cookie itself, so that
// Secure can be decided per request.
func newSessionManager(st *sessionStore) *scs.SessionManager {
	sm := scs.New()
	sm.Store = st
	sm.Codec = sessionCodec{}
	sm.Lifetime = SessionMaxAge
	sm.IdleTimeout = SessionIdleTimeout
	sm.HashTokenInStore = true
	sm.Cookie.Name = SessionCookie
	return sm
}

// LoadAndSave loads the session named by the request's cookie into the request context and
// saves it before the response is written, like SCS's own LoadAndSave. It differs in writing
// the cookie itself: SCS takes Secure from a fixed setting, but musicd serves plain HTTP on
// the LAN and HTTPS behind a proxy at the same time, so secure(r) decides it per request.
func (s *Service) LoadAndSave(next http.Handler, secure func(*http.Request) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Cookie")
		var token string
		if c, err := r.Cookie(SessionCookie); err == nil {
			token = c.Value
		}
		ctx, err := s.sessions.Load(r.Context(), token)
		if err != nil {
			s.log.Error().Err(err).Msg("load session")
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		r = r.WithContext(ctx)
		sw := &sessionWriter{ResponseWriter: w, save: func() { s.saveSession(w, r, secure != nil && secure(r)) }}
		next.ServeHTTP(sw, r)
		sw.saveOnce()
	})
}

// saveSession commits a modified session and sets or clears the cookie.
func (s *Service) saveSession(w http.ResponseWriter, r *http.Request, secure bool) {
	ctx := r.Context()
	cookie := &http.Cookie{Name: SessionCookie, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure}
	switch s.sessions.Status(ctx) {
	case scs.Modified:
		token, expiry, err := s.sessions.Commit(ctx)
		if err != nil {
			s.log.Error().Err(err).Msg("save session")
			return
		}
		cookie.Value = token
		cookie.Expires = time.Unix(expiry.Unix()+1, 0)
		cookie.MaxAge = int(time.Until(expiry).Seconds() + 1)
	case scs.Destroyed:
		cookie.Expires = time.Unix(1, 0)
		cookie.MaxAge = -1
	default:
		return
	}
	w.Header().Add("Set-Cookie", cookie.String())
	w.Header().Add("Cache-Control", `no-cache="Set-Cookie"`)
}

// sessionWriter saves the session just before the response header goes out.
type sessionWriter struct {
	http.ResponseWriter
	save  func()
	saved bool
}

func (sw *sessionWriter) saveOnce() {
	if !sw.saved {
		sw.saved = true
		sw.save()
	}
}

func (sw *sessionWriter) WriteHeader(code int) {
	sw.saveOnce()
	sw.ResponseWriter.WriteHeader(code)
}

func (sw *sessionWriter) Write(b []byte) (int, error) {
	sw.saveOnce()
	return sw.ResponseWriter.Write(b)
}

// The methods below pass the optional ResponseWriter interfaces through, saving the session
// first wherever the header could go out. http.ResponseController looks for FlushError and
// Hijack on the writer itself before it unwraps, so it goes through these too.

// ReadFrom keeps io.Copy's fast path (sendfile) for handlers that copy files.
func (sw *sessionWriter) ReadFrom(r io.Reader) (int64, error) {
	sw.saveOnce()
	if rf, ok := sw.ResponseWriter.(io.ReaderFrom); ok {
		return rf.ReadFrom(r)
	}
	return io.Copy(struct{ io.Writer }{sw.ResponseWriter}, r)
}

func (sw *sessionWriter) Flush() { _ = sw.FlushError() }

func (sw *sessionWriter) FlushError() error {
	sw.saveOnce()
	return http.NewResponseController(sw.ResponseWriter).Flush()
}

// Hijack saves the session (to the store; a hijacking handler writes its own response, so the
// cookie reaches the client only if that handler sent the header first, as WebSocket upgrades do).
func (sw *sessionWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	sw.saveOnce()
	return http.NewResponseController(sw.ResponseWriter).Hijack()
}

// Unwrap lets http.ResponseController reach the underlying writer for everything else
// (deadlines, full duplex).
func (sw *sessionWriter) Unwrap() http.ResponseWriter { return sw.ResponseWriter }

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

// sessionIDLen is the length of a session ID: 16 base64url characters, 12 bytes of the hash.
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
	rows, err := s.db.R.QueryContext(ctx, `SELECT substr(token_hash, 1, ?), expiry, created_at, last_seen_at, user_agent, ip
		FROM login_session WHERE user_id = ? AND expiry > ? ORDER BY last_seen_at DESC`,
		sessionIDLen, userID, s.now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		sess := Session{UserID: userID}
		var expiry, created, seen int64
		if err := rows.Scan(&sess.ID, &expiry, &created, &seen, &sess.UserAgent, &sess.IP); err != nil {
			return nil, err
		}
		sess.CreatedAt, sess.LastSeenAt, sess.ExpiresAt = time.Unix(created, 0), time.Unix(seen, 0), time.Unix(expiry, 0)
		out = append(out, sess)
	}
	return out, rows.Err()
}

// validSessionID reports whether id has the form of a session ID from Sessions.
func validSessionID(id string) bool {
	b, err := base64.RawURLEncoding.Strict().DecodeString(id)
	return err == nil && len(id) == sessionIDLen && len(b) == sessionIDLen*6/8
}

// DeleteSessionByID ends the user's session with the given ID (from Sessions).
func (s *Service) DeleteSessionByID(ctx context.Context, userID int64, id string) error {
	if !validSessionID(id) {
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

// DeleteUserSessions ends every session of the user.
func (s *Service) DeleteUserSessions(ctx context.Context, userID int64) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM login_session WHERE user_id = ?`, userID)
	return err
}

// DeleteOtherSessions ends every session of the user except keepID (from CurrentSessionID).
func (s *Service) DeleteOtherSessions(ctx context.Context, userID int64, keepID string) error {
	return deleteOtherSessions(ctx, s.db.W, userID, keepID)
}

func deleteOtherSessions(ctx context.Context, q store.Querier, userID int64, keepID string) error {
	if !validSessionID(keepID) {
		return ErrNotFound
	}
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

// storeKey is the key SCS uses for a token when HashTokenInStore is set.
func storeKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// sessionCodec is SCS's gob encoding with the values sorted by key. Gob writes a map in Go's
// random iteration order, so with scs.GobCodec an unchanged session does not always encode to
// the same bytes; the store relies on it doing so to skip needless writes.
type sessionCodec struct{}

type sessionValue struct {
	Key   string
	Value any
}

type sessionData struct {
	Deadline time.Time
	Values   []sessionValue
}

func (sessionCodec) Encode(deadline time.Time, values map[string]any) ([]byte, error) {
	d := sessionData{Deadline: deadline, Values: make([]sessionValue, 0, len(values))}
	for k, v := range values {
		d.Values = append(d.Values, sessionValue{k, v})
	}
	slices.SortFunc(d.Values, func(a, b sessionValue) int { return cmp.Compare(a.Key, b.Key) })
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(&d); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (sessionCodec) Decode(b []byte) (time.Time, map[string]any, error) {
	var d sessionData
	if err := gob.NewDecoder(bytes.NewReader(b)).Decode(&d); err != nil {
		return time.Time{}, nil, err
	}
	values := make(map[string]any, len(d.Values))
	for _, kv := range d.Values {
		values[kv.Key] = kv.Value
	}
	return d.Deadline, values, nil
}

// decodes reports whether data is session data this musicd can read.
func decodes(data []byte) bool {
	_, _, err := sessionCodec{}.Decode(data)
	return err == nil
}

var errSessionWithoutUser = errors.New("auth: session has no user")

// sessionStore is an scs.CtxStore on the login_session table. SCS hands it the SHA-256 of each
// token (HashTokenInStore), never the token itself. The user ID, user agent and IP are copied
// out of the session data into columns, so a user's sessions can be listed and ended together.
type sessionStore struct {
	db  *store.DB
	now func() time.Time
}

var _ scs.CtxStore = (*sessionStore)(nil)

// FindCtx returns a session's data. A row that does not decode (written by an older or newer
// encoding of the session data) is deleted and reported as not found, so the user is asked to
// log in again instead of every request failing.
func (st *sessionStore) FindCtx(ctx context.Context, key string) ([]byte, bool, error) {
	var data []byte
	err := st.db.R.QueryRowContext(ctx, `SELECT data FROM login_session WHERE token_hash = ? AND expiry > ?`,
		key, st.now().Unix()).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !decodes(data) {
		_, _ = st.db.W.ExecContext(ctx, `DELETE FROM login_session WHERE token_hash = ?`, key)
		return nil, false, nil
	}
	return data, true, nil
}

// CommitCtx saves a session. With an idle timeout SCS commits on every request; the row is only
// rewritten when the data changed or the expiry moved by at least touchInterval, so ordinary
// requests do not each cost a database write. sessionCodec makes "the data changed" a byte comparison.
func (st *sessionStore) CommitCtx(ctx context.Context, key string, data []byte, expiry time.Time) error {
	_, values, err := sessionCodec{}.Decode(data)
	if err != nil {
		return err
	}
	userID, ok := values[keyUserID].(int64)
	if !ok || userID == 0 {
		return errSessionWithoutUser
	}
	ua, _ := values[keyUserAgent].(string)
	ip, _ := values[keyIP].(string)
	now := st.now().Unix()
	_, err = st.db.W.ExecContext(ctx, `INSERT INTO login_session(token_hash, user_id, data, expiry, created_at, last_seen_at, user_agent, ip)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(token_hash) DO UPDATE SET user_id = excluded.user_id, data = excluded.data,
			expiry = excluded.expiry, last_seen_at = excluded.last_seen_at,
			user_agent = excluded.user_agent, ip = excluded.ip
		WHERE login_session.data != excluded.data OR excluded.expiry - login_session.expiry >= ?`,
		key, userID, data, expiry.Unix(), now, now, ua, ip, int64(touchInterval/time.Second))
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
