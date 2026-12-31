package subsonic

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/auth"
	"github.com/brassy/brassy/internal/netutil"
)

// Accounts turns on logins with Brassy accounts (auth.enabled; docs/AUTH.md, "OpenSubsonic").
// Apps log in with the account's username and one of its app passwords, or with an API token as
// apiKey. API.Accounts is nil when logins are off, and the subsonic.* settings are used instead.
type Accounts struct {
	Service *auth.Service
	// Limiter is shared with the web login, so failures anywhere count together.
	Limiter  *auth.LoginLimiter
	ClientIP *netutil.ClientIP
	Log      zerolog.Logger

	// afterCheck, if set, runs once a login has passed the limiter's Check (tests only).
	afterCheck func()
}

var errWrongCredentials = &apiError{Code: codeWrongCredentials, Message: "Wrong username or password"}

// passwordMatches reports whether the p, or t and s, parameters of a request prove that the
// client knows password. p may be hex-encoded with an "enc:" prefix; t is md5(password + s).
func passwordMatches(password, p, t, s string) bool {
	if t != "" && s != "" {
		sum := md5.Sum([]byte(password + s))
		return equal(strings.ToLower(t), hex.EncodeToString(sum[:]))
	}
	if hexed, ok := strings.CutPrefix(p, "enc:"); ok {
		b, err := hex.DecodeString(hexed)
		if err != nil {
			return false
		}
		p = string(b)
	}
	return p != "" && equal(p, password)
}

// login checks the credentials of c against the accounts and returns the user.
func (ac *Accounts) login(c *call, key, u, p, t, s string) (auth.User, error) {
	ip := ac.ClientIP.Of(c.r)
	// An API token carries no username (u is ""), so its failures count under the empty one.
	if wait := ac.Limiter.Check(ip, u); wait > 0 {
		return auth.User{}, errTooMany(wait)
	}
	if ac.afterCheck != nil {
		ac.afterCheck()
	}
	if key != "" {
		user, _, err := ac.Service.TokenUser(c.ctx, key)
		if errors.Is(err, auth.ErrNotFound) {
			return auth.User{}, ac.failed(c, ip, u, nil, "invalid API key",
				&apiError{Code: codeInvalidAPIKey, Message: "Invalid API key"})
		}
		return user, err
	}
	user, secrets, err := ac.Service.AppPasswordSecrets(c.ctx, u)
	switch {
	case errors.Is(err, auth.ErrNotFound):
		return auth.User{}, ac.failed(c, ip, u, auth.ErrUnknownUser, "failed login", errWrongCredentials)
	case err != nil:
		return auth.User{}, err
	}
	for _, sec := range secrets {
		if passwordMatches(sec.Secret, p, t, s) {
			// Let in even over the limit: apps send valid requests in parallel with others.
			ac.Limiter.Succeed(ip, u)
			if err := ac.Service.TouchAppPassword(c.ctx, sec.ID); err != nil {
				ac.Log.Warn().Err(err).Msg("record app password use")
			}
			return user, nil
		}
	}
	return auth.User{}, ac.failed(c, ip, u, auth.ErrInvalidCredentials, "failed login", errWrongCredentials)
}

func errTooMany(wait time.Duration) error {
	secs := int((wait + time.Second - 1) / time.Second)
	return &apiError{
		Code:    codeGeneric,
		Message: "Too many failed logins; try again in " + strconv.Itoa(secs) + " seconds",
	}
}

// failed records a failed login and logs it without the username, which people sometimes type
// their password into. err tells whether the username exists, when there was one. It returns
// answer, or the "Too many failed logins" error if parallel attempts have used up the limit.
func (ac *Accounts) failed(c *call, ip netip.Addr, name string, err error, what string, answer error) error {
	ev := ac.Log.Warn().Str("ip", ip.String()).Str("path", c.r.URL.Path)
	if err != nil {
		ev = ev.Bool("user_exists", !errors.Is(err, auth.ErrUnknownUser))
	}
	ev.Msg(what)
	if wait := ac.Limiter.Fail(ip, name); wait > 0 {
		return errTooMany(wait)
	}
	return answer
}
