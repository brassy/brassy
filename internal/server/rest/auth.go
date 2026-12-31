package rest

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/auth"
	"github.com/brassy/brassy/internal/netutil"
)

// Auth turns on logins for the API (auth.enabled). API.Auth is nil when they are off, and the
// API then behaves as if every request came from an admin.
type Auth struct {
	Service  *auth.Service
	Limiter  *auth.LoginLimiter
	ClientIP *netutil.ClientIP
	Log      zerolog.Logger
	// SetupURL is logged with the setup code, for example "http://192.0.2.10:8080/".
	SetupURL string

	setupMu   sync.Mutex
	setupCode string

	// hasUsers becomes true once an account exists and stays true: the last admin cannot be
	// deleted, so the server does not go back to needing setup. Until then, each check asks the
	// database, so an account created with "brassyd user add" while the server runs counts at once.
	hasUsers atomic.Bool

	// afterCheck, if set, runs once a login has passed the limiter's Check (tests only).
	afterCheck func()
}

// needsSetup reports whether no account exists yet.
func (au *Auth) needsSetup(ctx context.Context) (bool, error) {
	if au.hasUsers.Load() {
		return false, nil
	}
	n, err := au.Service.UserCount(ctx)
	if err != nil {
		return false, err
	}
	if n > 0 {
		au.hasUsers.Store(true)
	}
	return n == 0, nil
}

// access is who may call a route.
type access int

const (
	accessUser   access = iota // any logged-in user
	accessAdmin                // admins only
	accessPublic               // anyone, also without a login
)

type principalKey struct{}

// principal is who made a request: a user, logged in by a session or an API token.
type principal struct {
	User      auth.User
	SessionID int64 // the web UI session the request came with; 0 for an API token
	// check looks the session or token up again; auth.ErrNotFound means it was revoked or expired.
	check func(context.Context) error
}

func principalFrom(ctx context.Context) (principal, bool) {
	p, ok := ctx.Value(principalKey{}).(principal)
	return p, ok
}

func errUnauthorized(msg string) error {
	return &apiError{http.StatusUnauthorized, "unauthorized", msg}
}
func errForbidden(msg string) error { return &apiError{http.StatusForbidden, "forbidden", msg} }

var errSetupRequired = &apiError{
	http.StatusUnauthorized, "setup_required",
	"no account exists yet; create the admin account first",
}

// protect is the middleware in front of every /api/v1 route when logins are on: the
// cross-origin check for cookie requests, and finding out who is asking. Whether the route lets
// them in is decided per route, by guard.
func (au *Auth) protect(next http.Handler) http.Handler {
	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeAPIError(w, errForbidden("cross-origin request refused"))
	}))
	withSession := cop.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if c, err := r.Cookie(auth.SessionCookie); err == nil {
			u, sess, err := au.Service.SessionUser(ctx, c.Value)
			switch {
			case err == nil:
				ctx = context.WithValue(ctx, principalKey{}, principal{
					User: u, SessionID: sess.ID,
					check: func(ctx context.Context) error {
						_, _, err := au.Service.SessionUser(ctx, c.Value)
						return err
					},
				})
			case !errors.Is(err, auth.ErrNotFound):
				writeAPIError(w, err)
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Every API response may hold private data or a secret shown once.
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Add("Vary", "Cookie")
		setNoFraming(h)
		// Browsers never attach Authorization on their own, so a bearer request cannot be forged
		// by another site and skips the cross-origin check; API clients need not send Origin.
		// A bearer request is identified by its token alone, and any session cookie is ignored.
		if tok, ok := bearerToken(r); ok {
			u, _, err := au.Service.TokenUser(r.Context(), tok)
			if err != nil {
				writeAPIError(w, errUnauthorized("invalid API token"))
				return
			}
			p := principal{User: u, check: func(ctx context.Context) error {
				_, _, err := au.Service.TokenUser(ctx, tok)
				return err
			}}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
			return
		}
		withSession.ServeHTTP(w, r)
	})
}

// startSession logs u in: it ends the session the request came with, if any, so a token planted
// in the browser is never promoted, and sets the cookie for a new one.
func (au *Auth) startSession(w http.ResponseWriter, r *http.Request, u auth.User, ip netip.Addr) error {
	ctx := r.Context()
	if c, err := r.Cookie(auth.SessionCookie); err == nil {
		if err := au.Service.Logout(ctx, c.Value); err != nil {
			return err
		}
	}
	token, sess, err := au.Service.Login(ctx, u, r.UserAgent(), ip.String())
	if err != nil {
		return err
	}
	au.setCookie(w, r, token, sess.CreatedAt.Add(auth.SessionMaxAge))
	return nil
}

// endSession logs out the session the request came with and clears its cookie.
func (au *Auth) endSession(w http.ResponseWriter, r *http.Request) error {
	if c, err := r.Cookie(auth.SessionCookie); err == nil {
		if err := au.Service.Logout(r.Context(), c.Value); err != nil {
			return err
		}
	}
	au.setCookie(w, r, "", time.Time{})
	return nil
}

// setCookie sets the session cookie, or clears it when token is "". Secure is decided per
// request: Brassy serves plain HTTP on the LAN and HTTPS behind a proxy at the same time.
func (au *Auth) setCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	c := &http.Cookie{
		Name: auth.SessionCookie, Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: au.isHTTPS(r),
	}
	if token == "" {
		c.MaxAge = -1
	} else {
		c.Expires = expires
		c.MaxAge = int(time.Until(expires).Seconds())
	}
	http.SetCookie(w, c)
}

// NoFraming stops other sites from showing h inside a frame, where a logged-in user could be
// tricked into clicking through the UI. It is used for the web UI when logins are on.
func NoFraming(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setNoFraming(w.Header())
		h.ServeHTTP(w, r)
	})
}

func setNoFraming(h http.Header) {
	h.Set("Content-Security-Policy", "frame-ancestors 'none'")
	h.Set("X-Frame-Options", "DENY")
}

// isHTTPS reports whether the client reached Brassy over HTTPS: directly, or through a trusted
// proxy that says so in X-Forwarded-Proto. Like X-Forwarded-For, the header is believed only from
// http.trusted_proxies, so one rule covers both.
func (au *Auth) isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return au.ClientIP.FromTrustedProxy(r) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func bearerToken(r *http.Request) (string, bool) {
	scheme, tok, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	tok = strings.TrimSpace(tok)
	return tok, tok != ""
}

// guard enforces a route's access level. With logins off, everything is allowed.
func (a *API) guard(level access, next http.Handler) http.Handler {
	if a.Auth == nil || level == accessPublic {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		switch {
		case !ok:
			if setup, err := a.Auth.needsSetup(r.Context()); err == nil && setup {
				writeAPIError(w, errSetupRequired)
				return
			}
			writeAPIError(w, errUnauthorized("log in first"))
		case level == accessAdmin && !p.User.IsAdmin:
			writeAPIError(w, errForbidden("this needs the admin role"))
		default:
			next.ServeHTTP(w, r)
		}
	})
}

// clientIP is the request's client address, as the rate limits and logs see it.
func (au *Auth) clientIP(r *http.Request) netip.Addr { return au.ClientIP.Of(r) }

// setupCodeAlphabet has no characters that are easily confused (0/O, 1/I/L).
const setupCodeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

// SetupCode returns the code that POST /auth/setup asks for, creating and logging it on first
// use. It exists only in memory, so each start has a new one.
func (au *Auth) SetupCode() string {
	au.setupMu.Lock()
	defer au.setupMu.Unlock()
	if au.setupCode == "" {
		au.setupCode = auth.RandomString(8, setupCodeAlphabet)
		au.Log.Warn().Str("setup_code", au.setupCode).Str("url", au.SetupURL).
			Msg("no account exists yet: open the web UI and create the admin account with this setup code")
	}
	return au.setupCode
}

// LogSetupCodeIfNeeded logs the setup code at startup when there is no account yet.
func (au *Auth) LogSetupCodeIfNeeded(ctx context.Context) error {
	setup, err := au.needsSetup(ctx)
	if err == nil && setup {
		au.SetupCode()
	}
	return err
}

func (au *Auth) checkSetupCode(code string) bool {
	want := au.SetupCode()
	got := strings.ToUpper(strings.Join(strings.Fields(code), ""))
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// checkLimit returns a 429 error if ip may not try to log in as username yet.
func (au *Auth) checkLimit(w http.ResponseWriter, ip netip.Addr, username string) error {
	if err := tooMany(w, au.Limiter.Check(ip, username)); err != nil {
		return err
	}
	if au.afterCheck != nil {
		au.afterCheck()
	}
	return nil
}

// tooMany sets Retry-After and returns a 429 error, or nil if wait is 0.
func tooMany(w http.ResponseWriter, wait time.Duration) error {
	if wait <= 0 {
		return nil
	}
	w.Header().Set("Retry-After", strconv.Itoa(int(wait/time.Second)))
	return &apiError{
		http.StatusTooManyRequests, "too_many_attempts",
		"too many failed logins; try again in " + wait.String(),
	}
}

// failed records a failed login and logs it without the username, which people sometimes
// type their password into. err is the credential error, or nil for a wrong setup code. It
// returns answer, or a 429 error if parallel attempts have used up the limit.
func (au *Auth) failed(
	w http.ResponseWriter, r *http.Request, ip netip.Addr, username string, err error, what string, answer error,
) error {
	ev := au.Log.Warn().Str("ip", ip.String()).Str("path", r.URL.Path)
	if err != nil {
		ev = ev.Bool("user_exists", !errors.Is(err, auth.ErrUnknownUser))
	}
	ev.Msg(what)
	if limited := tooMany(w, au.Limiter.Fail(ip, username)); limited != nil {
		return limited
	}
	return answer
}
