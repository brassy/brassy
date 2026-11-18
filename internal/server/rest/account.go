package rest

import (
	"errors"
	"net/http"
	"time"

	"github.com/tallica/music-server/internal/auth"
)

type routeFunc func(level access, pattern string, fn func(w http.ResponseWriter, r *http.Request) error)

// registerAuth mounts /auth, /me and /users (docs/AUTH.md, "API").
func (a *API) registerAuth(route routeFunc) {
	route(accessPublic, "GET /auth/status", a.authStatus)
	route(accessPublic, "POST /auth/setup", a.authSetup)
	route(accessPublic, "POST /auth/login", a.authLogin)
	route(accessPublic, "POST /auth/logout", a.authLogout)

	route(accessUser, "GET /me", a.me)
	route(accessUser, "PUT /me/password", a.mePassword)
	route(accessUser, "GET /me/sessions", a.meSessions)
	route(accessUser, "DELETE /me/sessions/{id}", a.meDeleteSession)
	route(accessUser, "GET /me/tokens", a.meTokens)
	route(accessUser, "POST /me/tokens", a.meCreateToken)
	route(accessUser, "DELETE /me/tokens/{id}", a.meDeleteToken)
	route(accessUser, "GET /me/app-passwords", a.meAppPasswords)
	route(accessUser, "POST /me/app-passwords", a.meCreateAppPassword)
	route(accessUser, "DELETE /me/app-passwords/{id}", a.meDeleteAppPassword)

	route(accessAdmin, "GET /users", a.users)
	route(accessAdmin, "POST /users", a.createUser)
	route(accessAdmin, "PUT /users/{id}", a.updateUser)
	route(accessAdmin, "DELETE /users/{id}", a.deleteUser)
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
	n, err := a.Auth.Service.UserCount(r.Context())
	if err != nil {
		return err
	}
	out := map[string]any{"enabled": true, "setup": n == 0}
	if n == 0 {
		a.Auth.SetupCode() // make sure it is in the log
	}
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
	if a.Auth == nil {
		return errAuthOff
	}
	var in credentials
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	ip := a.Auth.clientIP(r)
	if a.Auth.limited(w, ip, in.Username) {
		return nil
	}
	if n, err := a.Auth.Service.UserCount(ctx); err != nil {
		return err
	} else if n == 0 {
		return errSetupRequired
	}
	u, err := a.Auth.Service.Authenticate(ctx, in.Username, in.Password)
	if errors.Is(err, auth.ErrInvalidCredentials) {
		a.Auth.failed(r, ip, in.Username, err, "failed login")
		return authError(err)
	}
	if err != nil {
		return err
	}
	a.Auth.Limiter.Succeed(ip, in.Username)
	if err := a.Auth.Service.Login(ctx, u, r.UserAgent(), ip.String()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) authSetup(w http.ResponseWriter, r *http.Request) error {
	if a.Auth == nil {
		return errAuthOff
	}
	var in struct {
		Code string `json:"code"`
		credentials
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	ip := a.Auth.clientIP(r)
	if a.Auth.limited(w, ip, in.Username) {
		return nil
	}
	if n, err := a.Auth.Service.UserCount(ctx); err != nil {
		return err
	} else if n > 0 {
		return authError(auth.ErrSetupDone)
	}
	if !a.Auth.checkSetupCode(in.Code) {
		a.Auth.failed(r, ip, in.Username, nil, "wrong setup code")
		return &apiError{http.StatusUnauthorized, "wrong_setup_code", "wrong setup code; it is in the server log"}
	}
	u, err := a.Auth.Service.CreateFirstAdmin(ctx, in.Username, in.Password)
	if err != nil {
		return authError(err)
	}
	a.Auth.Limiter.Succeed(ip, in.Username)
	a.Auth.Log.Info().Str("ip", ip.String()).Msg("admin account created through the setup page")
	if err := a.Auth.Service.Login(ctx, u, r.UserAgent(), ip.String()); err != nil {
		return err
	}
	return ok(w, toUserJSON(u))
}

func (a *API) authLogout(w http.ResponseWriter, r *http.Request) error {
	if a.Auth == nil {
		return errAuthOff
	}
	if err := a.Auth.Service.Logout(r.Context()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// current returns the logged-in user. Routes under /me are only reached with one, but with
// logins off there is nobody to be.
func (a *API) current(r *http.Request) (principal, error) {
	if a.Auth == nil {
		return principal{}, errAuthOff
	}
	p, ok := principalFrom(r.Context())
	if !ok {
		return principal{}, errUnauthorized("log in first")
	}
	return p, nil
}

func (a *API) me(w http.ResponseWriter, r *http.Request) error {
	p, err := a.current(r)
	if err != nil {
		return err
	}
	return ok(w, toUserJSON(p.User))
}

func (a *API) mePassword(w http.ResponseWriter, r *http.Request) error {
	p, err := a.current(r)
	if err != nil {
		return err
	}
	var in struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	ip := a.Auth.clientIP(r)
	if a.Auth.limited(w, ip, p.User.Username) {
		return nil
	}
	// Keep the session this request came with; a token request keeps none.
	err = a.Auth.Service.ChangePassword(ctx, p.User.ID, in.Current, in.New, a.Auth.Service.CurrentSessionID(ctx))
	if errors.Is(err, auth.ErrInvalidCredentials) {
		a.Auth.failed(r, ip, p.User.Username, err, "wrong current password")
		return &apiError{http.StatusForbidden, "wrong_password", "the current password is wrong"}
	}
	if err != nil {
		return authError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) meSessions(w http.ResponseWriter, r *http.Request) error {
	p, err := a.current(r)
	if err != nil {
		return err
	}
	list, err := a.Auth.Service.Sessions(r.Context(), p.User.ID)
	if err != nil {
		return err
	}
	cur := a.Auth.Service.CurrentSessionID(r.Context())
	type sessionJSON struct {
		ID        string `json:"id"`
		Current   bool   `json:"current"`
		CreatedAt int64  `json:"createdAt"`
		LastSeen  int64  `json:"lastSeenAt"`
		ExpiresAt int64  `json:"expiresAt"`
		UserAgent string `json:"userAgent"`
		IP        string `json:"ip"`
	}
	out := make([]sessionJSON, 0, len(list))
	for _, s := range list {
		out = append(out, sessionJSON{ID: s.ID, Current: s.ID == cur, CreatedAt: s.CreatedAt.Unix(),
			LastSeen: s.LastSeenAt.Unix(), ExpiresAt: s.ExpiresAt.Unix(), UserAgent: s.UserAgent, IP: s.IP})
	}
	return ok(w, map[string]any{"items": out})
}

func (a *API) meDeleteSession(w http.ResponseWriter, r *http.Request) error {
	p, err := a.current(r)
	if err != nil {
		return err
	}
	if err := a.Auth.Service.DeleteSessionByID(r.Context(), p.User.ID, r.PathValue("id")); err != nil {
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
	return secretJSON{ID: t.ID, Name: t.Name, CreatedAt: t.CreatedAt.Unix(), LastUsedAt: unixPtr(t.LastUsedAt), Secret: secret}
}

func appPasswordJSON(ap auth.AppPassword, secret string) secretJSON {
	return secretJSON{ID: ap.ID, Name: ap.Name, CreatedAt: ap.CreatedAt.Unix(), LastUsedAt: unixPtr(ap.LastUsedAt), Secret: secret}
}

type nameBody struct {
	Name string `json:"name"`
}

func (a *API) meTokens(w http.ResponseWriter, r *http.Request) error {
	p, err := a.current(r)
	if err != nil {
		return err
	}
	list, err := a.Auth.Service.Tokens(r.Context(), p.User.ID)
	if err != nil {
		return err
	}
	out := make([]secretJSON, 0, len(list))
	for _, t := range list {
		out = append(out, tokenJSON(t, ""))
	}
	return ok(w, map[string]any{"items": out})
}

func (a *API) meCreateToken(w http.ResponseWriter, r *http.Request) error {
	p, err := a.current(r)
	if err != nil {
		return err
	}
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

func (a *API) meDeleteToken(w http.ResponseWriter, r *http.Request) error {
	p, err := a.current(r)
	if err != nil {
		return err
	}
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

func (a *API) meAppPasswords(w http.ResponseWriter, r *http.Request) error {
	p, err := a.current(r)
	if err != nil {
		return err
	}
	list, err := a.Auth.Service.AppPasswords(r.Context(), p.User.ID)
	if err != nil {
		return err
	}
	out := make([]secretJSON, 0, len(list))
	for _, ap := range list {
		out = append(out, appPasswordJSON(ap, ""))
	}
	return ok(w, map[string]any{"items": out})
}

func (a *API) meCreateAppPassword(w http.ResponseWriter, r *http.Request) error {
	p, err := a.current(r)
	if err != nil {
		return err
	}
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

func (a *API) meDeleteAppPassword(w http.ResponseWriter, r *http.Request) error {
	p, err := a.current(r)
	if err != nil {
		return err
	}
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

func (a *API) users(w http.ResponseWriter, r *http.Request) error {
	if a.Auth == nil {
		return errAuthOff
	}
	list, err := a.Auth.Service.Users(r.Context())
	if err != nil {
		return err
	}
	out := make([]userJSON, 0, len(list))
	for _, u := range list {
		out = append(out, toUserJSON(u))
	}
	return ok(w, map[string]any{"items": out})
}

func (a *API) createUser(w http.ResponseWriter, r *http.Request) error {
	if a.Auth == nil {
		return errAuthOff
	}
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
func (a *API) updateUser(w http.ResponseWriter, r *http.Request) error {
	if a.Auth == nil {
		return errAuthOff
	}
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
	ctx := r.Context()
	svc := a.Auth.Service
	u, err := svc.User(ctx, id)
	if err != nil {
		return authError(err)
	}
	// Check every field before changing anything, so a refused password does not leave a rename behind.
	name := u.Username
	if in.Username != nil {
		if name, err = auth.NormalizeUsername(*in.Username); err != nil {
			return authError(err)
		}
	}
	if in.Password != nil {
		if err := auth.CheckPassword(name, *in.Password); err != nil {
			return authError(err)
		}
	}
	if in.Admin != nil && !*in.Admin && u.IsAdmin {
		if err := svc.CheckCanDemote(ctx, id); err != nil {
			return authError(err)
		}
	}
	if in.Username != nil {
		if err := svc.RenameUser(ctx, id, *in.Username); err != nil {
			return authError(err)
		}
	}
	if in.Password != nil {
		// A reset signs the user out everywhere, except an admin resetting their own password
		// keeps the session they are using.
		keep := ""
		if p, _ := principalFrom(ctx); p.User.ID == id {
			keep = svc.CurrentSessionID(ctx)
		}
		if err := svc.SetPassword(ctx, id, *in.Password, keep); err != nil {
			return authError(err)
		}
	}
	if in.Admin != nil {
		if err := svc.SetAdmin(ctx, id, *in.Admin); err != nil {
			return authError(err)
		}
	}
	if u, err = svc.User(ctx, id); err != nil {
		return authError(err)
	}
	return ok(w, toUserJSON(u))
}

func (a *API) deleteUser(w http.ResponseWriter, r *http.Request) error {
	if a.Auth == nil {
		return errAuthOff
	}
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
