// Package auth stores user accounts, login sessions, API tokens and app passwords, and checks
// credentials. See docs/AUTH.md.
package auth

import (
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/alexedwards/scs/v2"

	"github.com/tallica/music-server/internal/store"
)

// Errors returned by Service. A PolicyError is returned for a refused username or password.
var (
	ErrNotFound           = errors.New("auth: not found")
	ErrUsernameTaken      = errors.New("auth: username already taken")
	ErrLastAdmin          = errors.New("auth: the last admin cannot be removed or made a plain user")
	ErrInvalidCredentials = errors.New("auth: wrong username or password")
	ErrSetupDone          = errors.New("auth: an account already exists")
	ErrNoKey              = errors.New("auth: no secret key loaded")
)

// Session lifetimes.
const (
	SessionIdleTimeout = 30 * 24 * time.Hour
	SessionMaxAge      = 365 * 24 * time.Hour
	// touchInterval is how often last_seen_at and last_used_at are written at most.
	touchInterval = time.Hour
)

// Service is the account store. It is safe for concurrent use.
type Service struct {
	db     *store.DB
	hasher *Hasher
	now    func() time.Time
	aead   cipher.AEAD // nil until LoadKey; needed only for app passwords

	sessionStore *sessionStore
	sessions     *scs.SessionManager
}

// Option configures a Service.
type Option func(*Service)

// WithParams sets the argon2id parameters. Tests use it to make hashing cheap.
func WithParams(p Params) Option {
	return func(s *Service) { s.hasher = NewHasher(p, 0) }
}

// WithClock sets the clock, for tests.
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// New returns a Service backed by db.
func New(db *store.DB, opts ...Option) *Service {
	s := &Service{db: db, hasher: NewHasher(DefaultParams, 0), now: time.Now}
	for _, o := range opts {
		o(s)
	}
	s.sessionStore = &sessionStore{db: db, codec: scs.GobCodec{}, now: func() time.Time { return s.now() }}
	s.sessions = newSessionManager(s.sessionStore)
	return s
}

// User is an account.
type User struct {
	ID                int64     `json:"id"`
	Username          string    `json:"username"`
	IsAdmin           bool      `json:"admin"`
	CreatedAt         time.Time `json:"created_at"`
	PasswordChangedAt time.Time `json:"password_changed_at"`
}

const userCols = `id, username, is_admin, created_at, password_changed_at`

func scanUser(sc interface{ Scan(...any) error }, extra ...any) (User, error) {
	var u User
	var created, changed int64
	err := sc.Scan(append([]any{&u.ID, &u.Username, &u.IsAdmin, &created, &changed}, extra...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	u.CreatedAt, u.PasswordChangedAt = time.Unix(created, 0), time.Unix(changed, 0)
	return u, err
}

// randomBytes returns n random bytes.
func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error
	return b
}

// randomString returns n characters drawn uniformly from alphabet.
func randomString(n int, alphabet string) string {
	var sb strings.Builder
	limit := 256 - 256%len(alphabet) // reject bytes that would bias the result
	for sb.Len() < n {
		for _, b := range randomBytes(n) {
			if int(b) < limit && sb.Len() < n {
				sb.WriteByte(alphabet[int(b)%len(alphabet)])
			}
		}
	}
	return sb.String()
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func unixOrNil(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.Unix(v.Int64, 0)
	return &t
}

// truncate shortens s to at most n bytes without splitting a character.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// checkName trims a token or app password name and checks that it is 1–100 bytes long.
func checkName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", &PolicyError{"The name is empty."}
	}
	return truncate(name, 100), nil
}
