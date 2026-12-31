package rest

import (
	"errors"
	"net/http"
	"time"

	"github.com/brassy/brassy/internal/auth"
)

type routeFunc func(level access, pattern string, fn func(w http.ResponseWriter, r *http.Request) error)

// userHandler is a route that needs a logged-in user, which guard has already found.
type userHandler func(w http.ResponseWriter, r *http.Request, p principal) error

// registerAuth mounts /auth, /me and /users (docs/AUTH.md, "API"). With logins off, every route
// but GET /auth/status answers errAuthOff.
func (a *API) registerAuth(route routeFunc) {
	on := a.whenAuthOn
	user := func(level access, pattern string, fn userHandler) { route(level, pattern, a.withUser(fn)) }

	route(accessPublic, "GET /auth/status", a.authStatus)
	route(accessPublic, "POST /auth/setup", on(a.authSetup))
	route(accessPublic, "POST /auth/login", on(a.authLogin))
	route(accessPublic, "POST /auth/logout", on(a.authLogout))

	user(accessUser, "GET /me", a.me)
	user(accessUser, "PUT /me/password", a.mePassword)
	user(accessUser, "GET /me/sessions", a.meSessions)
	user(accessUser, "DELETE /me/sessions/{id}", a.meDeleteSession)
	user(accessUser, "GET /me/tokens", a.meTokens)
	user(accessUser, "POST /me/tokens", a.meCreateToken)
	user(accessUser, "DELETE /me/tokens/{id}", a.meDeleteToken)
	user(accessUser, "GET /me/app-passwords", a.meAppPasswords)
	user(accessUser, "POST /me/app-passwords", a.meCreateAppPassword)
	user(accessUser, "DELETE /me/app-passwords/{id}", a.meDeleteAppPassword)

	user(accessAdmin, "GET /users", a.users)
	user(accessAdmin, "POST /users", a.createUser)
	user(accessAdmin, "PUT /users/{id}", a.updateUser)
	user(accessAdmin, "DELETE /users/{id}", a.deleteUser)
}

// whenAuthOn answers errAuthOff instead of calling fn while logins are off.
func (a *API) whenAuthOn(
	fn func(w http.ResponseWriter, r *http.Request) error,
) func(w http.ResponseWriter, r *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		if a.Auth == nil {
			return errAuthOff
		}
		return fn(w, r)
	}
}

// withUser calls fn with the logged-in user. guard lets only logged-in requests through to
// user and admin routes; with logins off there is nobody to be, so they answer errAuthOff.
func (a *API) withUser(fn userHandler) func(w http.ResponseWriter, r *http.Request) error {
	return a.whenAuthOn(func(w http.ResponseWriter, r *http.Request) error {
		p, ok := principalFrom(r.Context())
		if !ok {
			return errUnauthorized("log in first")
		}
		return fn(w, r, p)
	})
}

// items wraps a list in the {"items": [...]} shape, converting each element with f.
func items[T, J any](list []T, f func(T) J) map[string]any {
	out := make([]J, 0, len(list))
	for _, v := range list {
		out = append(out, f(v))
	}
	return map[string]any{"items": out}
}

var errAuthOff = &apiError{http.StatusNotFound, "auth_disabled", "logins are turned off (auth.enabled is false)"}

// authError maps errors from the auth package to API errors.
func authError(err error) error {
	var pe *auth.PolicyError
	switch {
	case errors.As(err, &pe):
		return errBadRequest(pe.Msg)
	case errors.Is(err, auth.ErrNotFound):
		return errNotFound("not found")
	case errors.Is(err, auth.ErrUsernameTaken):
		return errConflict("that username is already taken")
	case errors.Is(err, auth.ErrLastAdmin):
		return &apiError{http.StatusConflict, "last_admin", "the last admin cannot be deleted or made a plain user"}
	case errors.Is(err, auth.ErrSetupDone):
		return &apiError{http.StatusConflict, "setup_done", "an account already exists"}
	case errors.Is(err, auth.ErrInvalidCredentials):
		return errUnauthorized("wrong username or password")
	}
	return err
}

// userJSON is a user as the API shows it.
type userJSON struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Admin    bool   `json:"admin"`
	Created  int64  `json:"createdAt"`
}

func toUserJSON(u auth.User) userJSON {
	return userJSON{ID: u.ID, Username: u.Username, Admin: u.IsAdmin, Created: u.CreatedAt.Unix()}
}

func (a *API) authStatus(w http.ResponseWriter, r *http.Request) error {
	if a.Auth == nil {
		return ok(w, map[string]any{"enabled": false, "setup": false})
	}
	setup, err := a.Auth.needsSetup(r.Context())
	if err != nil {
		return err
	}
	out := map[string]any{"enabled": true, "setup": setup}
	if p, ok := principalFrom(r.Context()); ok {
		out["user"] = toUserJSON(p.User)
	}
	return ok(w, out)
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (a *API) authLogin(w http.ResponseWriter, r *http.Request) error {
	var in credentials
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	ip := a.Auth.clientIP(r)
	if err := a.Auth.checkLimit(w, ip, in.Username); err != nil {
		return err
	}
	if setup, err := a.Auth.needsSetup(ctx); err != nil {
		return err
	} else if setup {
		return errSetupRequired
	}
	u, err := a.Auth.Service.Authenticate(ctx, in.Username, in.Password)
	if errors.Is(err, auth.ErrInvalidCredentials) {
		return a.Auth.failed(w, r, ip, in.Username, err, "failed login", authError(err))
	}
	if err != nil {
		return err
	}
	if err := tooMany(w, a.Auth.Limiter.Succeed(ip, in.Username)); err != nil {
		return err
	}
	if err := a.Auth.startSession(w, r, u, ip); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) authSetup(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Code string `json:"code"`
		credentials
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	ip := a.Auth.clientIP(r)
	if err := a.Auth.checkLimit(w, ip, in.Username); err != nil {
		return err
	}
	if setup, err := a.Auth.needsSetup(ctx); err != nil {
		return err
	} else if !setup {
		return authError(auth.ErrSetupDone)
	}
	if !a.Auth.checkSetupCode(in.Code) {
		return a.Auth.failed(w, r, ip, in.Username, nil, "wrong setup code",
			&apiError{http.StatusUnauthorized, "wrong_setup_code", "wrong setup code; it is in the server log"})
	}
	if err := tooMany(w, a.Auth.Limiter.Succeed(ip, in.Username)); err != nil {
		return err
	}
	u, err := a.Auth.Service.CreateFirstAdmin(ctx, in.Username, in.Password)
	if err != nil {
		return authError(err)
	}
	a.Auth.Log.Info().Str("ip", ip.String()).Msg("admin account created through the setup page")
	if err := a.Auth.startSession(w, r, u, ip); err != nil {
		return err
	}
	return ok(w, toUserJSON(u))
}

func (a *API) authLogout(w http.ResponseWriter, r *http.Request) error {
	if err := a.Auth.endSession(w, r); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) me(w http.ResponseWriter, r *http.Request, p principal) error {
	return ok(w, toUserJSON(p.User))
}

func (a *API) mePassword(w http.ResponseWriter, r *http.Request, p principal) error {
	var in struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	ip := a.Auth.clientIP(r)
	if err := a.Auth.checkLimit(w, ip, p.User.Username); err != nil {
		return err
	}
	_, err := a.Auth.Service.Authenticate(ctx, p.User.Username, in.Current)
	if errors.Is(err, auth.ErrInvalidCredentials) {
		// 403, not 401: the web UI treats any 401 as "logged out" and would leave the page.
		return a.Auth.failed(w, r, ip, p.User.Username, err, "wrong current password",
			&apiError{http.StatusForbidden, "wrong_password", "the current password is wrong"})
	}
	if err != nil {
		return err
	}
	if err := tooMany(w, a.Auth.Limiter.Succeed(ip, p.User.Username)); err != nil {
		return err
	}
	// Keep the session this request came with; a token request keeps none.
	if err := a.Auth.Service.SetPassword(ctx, p.User.ID, in.New, p.SessionID); err != nil {
		return authError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) meSessions(w http.ResponseWriter, r *http.Request, p principal) error {
	list, err := a.Auth.Service.Sessions(r.Context(), p.User.ID)
	if err != nil {
		return err
	}
	type sessionJSON struct {
		ID        int64  `json:"id"`
		Current   bool   `json:"current"`
		CreatedAt int64  `json:"createdAt"`
		LastSeen  int64  `json:"lastSeenAt"`
		ExpiresAt int64  `json:"expiresAt"`
		UserAgent string `json:"userAgent"`
		IP        string `json:"ip"`
	}
	return ok(w, items(list, func(s auth.Session) sessionJSON {
		return sessionJSON{
			ID: s.ID, Current: s.ID == p.SessionID, CreatedAt: s.CreatedAt.Unix(),
			LastSeen: s.LastSeenAt.Unix(), ExpiresAt: s.ExpiresAt.Unix(), UserAgent: s.UserAgent, IP: s.IP,
		}
	}))
}

func (a *API) meDeleteSession(w http.ResponseWriter, r *http.Request, p principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := a.Auth.Service.DeleteSession(r.Context(), p.User.ID, id); err != nil {
		return authError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type secretJSON struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	CreatedAt  int64  `json:"createdAt"`
	LastUsedAt *int64 `json:"lastUsedAt"`
	// Secret is only set in the response that creates it.
	Secret string `json:"secret,omitempty"`
}

func unixPtr(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	v := t.Unix()
	return &v
}

func tokenJSON(t auth.Token, secret string) secretJSON {
	return secretJSON{
		ID:         t.ID,
		Name:       t.Name,
		CreatedAt:  t.CreatedAt.Unix(),
		LastUsedAt: unixPtr(t.LastUsedAt),
		Secret:     secret,
	}
}

func appPasswordJSON(ap auth.AppPassword, secret string) secretJSON {
	return secretJSON{
		ID:         ap.ID,
		Name:       ap.Name,
		CreatedAt:  ap.CreatedAt.Unix(),
		LastUsedAt: unixPtr(ap.LastUsedAt),
		Secret:     secret,
	}
}

type nameBody struct {
	Name string `json:"name"`
}

func (a *API) meTokens(w http.ResponseWriter, r *http.Request, p principal) error {
	list, err := a.Auth.Service.Tokens(r.Context(), p.User.ID)
	if err != nil {
		return err
	}
	return ok(w, items(list, func(t auth.Token) secretJSON { return tokenJSON(t, "") }))
}

func (a *API) meCreateToken(w http.ResponseWriter, r *http.Request, p principal) error {
	var in nameBody
	if err := decode(r, &in); err != nil {
		return err
	}
	secret, t, err := a.Auth.Service.CreateToken(r.Context(), p.User.ID, in.Name)
	if err != nil {
		return authError(err)
	}
	writeJSON(w, http.StatusCreated, tokenJSON(t, secret))
	return nil
}

func (a *API) meDeleteToken(w http.ResponseWriter, r *http.Request, p principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := a.Auth.Service.DeleteToken(r.Context(), p.User.ID, id); err != nil {
		return authError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) meAppPasswords(w http.ResponseWriter, r *http.Request, p principal) error {
	list, err := a.Auth.Service.AppPasswords(r.Context(), p.User.ID)
	if err != nil {
		return err
	}
	return ok(w, items(list, func(ap auth.AppPassword) secretJSON { return appPasswordJSON(ap, "") }))
}

func (a *API) meCreateAppPassword(w http.ResponseWriter, r *http.Request, p principal) error {
	var in nameBody
	if err := decode(r, &in); err != nil {
		return err
	}
	secret, ap, err := a.Auth.Service.CreateAppPassword(r.Context(), p.User.ID, in.Name)
	if err != nil {
		return authError(err)
	}
	writeJSON(w, http.StatusCreated, appPasswordJSON(ap, secret))
	return nil
}

func (a *API) meDeleteAppPassword(w http.ResponseWriter, r *http.Request, p principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := a.Auth.Service.DeleteAppPassword(r.Context(), p.User.ID, id); err != nil {
		return authError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) users(w http.ResponseWriter, r *http.Request, _ principal) error {
	list, err := a.Auth.Service.Users(r.Context())
	if err != nil {
		return err
	}
	return ok(w, items(list, toUserJSON))
}

func (a *API) createUser(w http.ResponseWriter, r *http.Request, _ principal) error {
	var in struct {
		credentials
		Admin bool `json:"admin"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	u, err := a.Auth.Service.CreateUser(r.Context(), in.Username, in.Password, in.Admin)
	if err != nil {
		return authError(err)
	}
	writeJSON(w, http.StatusCreated, toUserJSON(u))
	return nil
}

// updateUser renames a user, resets their password or changes their role; each field is optional.
func (a *API) updateUser(w http.ResponseWriter, r *http.Request, p principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Username *string `json:"username"`
		Password *string `json:"password"`
		Admin    *bool   `json:"admin"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	// A new password signs the user out everywhere, except that an admin resetting their own
	// password keeps the session they are using (a token request has none to keep).
	var keep int64
	if p.User.ID == id {
		keep = p.SessionID
	}
	u, err := a.Auth.Service.UpdateUser(
		r.Context(),
		id,
		auth.UserUpdate{Username: in.Username, Password: in.Password, Admin: in.Admin},
		keep,
	)
	if err != nil {
		return authError(err)
	}
	return ok(w, toUserJSON(u))
}

func (a *API) deleteUser(w http.ResponseWriter, r *http.Request, _ principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := a.Auth.Service.DeleteUser(r.Context(), id); err != nil {
		return authError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
