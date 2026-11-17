# Authentication

Status: **design, not implemented.** This note describes how user accounts and logins will work
when `auth.enabled` is on. Once it is built, this file becomes the reference, and
[API.md](API.md), [DATA_MODEL.md](DATA_MODEL.md) and [PROTOCOLS.md](PROTOCOLS.md) take over the details.

## Goals

- Stop anyone on the network from using the web UI, the REST API and the OpenSubsonic API without logging in.
- Keep every network player working: UPnP renderers, Slimproto players and the WiiM Home app cannot log in.
- Upgrading must not lock anyone out. `auth.enabled` stays `false` by default, and with it off,
  musicd behaves exactly as it does today.
- Recovering from a forgotten password must not need SQL.
- The only new dependencies are `golang.org/x/crypto` (argon2id) and `golang.org/x/term` (hidden
  password prompt). Both are BSD-3-Clause and maintained by the Go team.

Not goals for now: OIDC, LDAP, logins via a reverse proxy's auth header, per-user libraries, and
per-user stars, ratings, history and playlists (see [Open questions](#open-questions)).

## What needs a login

| Surface | With `auth.enabled: true` |
|---|---|
| Web UI (`/`, static files) | The HTML and JS load without a login, so the login page can render. All data comes from `/api/v1` |
| REST API `/api/v1/*` | Session cookie or API token, except `/auth/login`, `/auth/setup` and `/auth/status` |
| WebSocket `/api/v1/events` | Session cookie or API token, checked on upgrade |
| OpenSubsonic `/rest/*` | App password or API token (see [OpenSubsonic](#opensubsonic)) |
| `/stream/{id}`, `/art/{id}` | **Open**, with `lan_only` as today. Renderers and the browser's `<audio>` element cannot send credentials |
| UPnP (`/desc.xml`, `/ctl/*`, `/upnp/event/*`, MediaServer) | **Open**. Control points and renderers have no way to log in |
| Slimproto (`/jsonrpc.js`, `/music/{id}/{file}`, TCP 3483) | **Open**, with `lan_only`. The WiiM Home app and players cannot log in |
| `/healthz` | **Open** |

Anyone on the LAN can therefore still browse the library over UPnP and stream a track whose ID they
know. That is inherent in the protocols. `upnp.mediaserver: false` turns off browsing over UPnP.

## Users and roles

There are two roles:

- **admin:** everything, including settings, scans, users and other users' sessions and tokens.
- **user:** browse, search, play on any player, manage the queue, star and rate, manage playlists,
  and manage their own password, sessions, tokens and app passwords.

The library, stars, ratings, play history and playlists are shared by all users, as they are today.
Roles control what someone may change, not what they see.

Usernames are 1–64 characters, case-insensitive (stored NFC-normalized, compared with `COLLATE NOCASE`).
Passwords are 8–1024 characters, with no composition rules.

## Passwords

- Hashed with **argon2id**: memory 19 MiB, 2 iterations, parallelism 1, a 16-byte random salt and a 32-byte
  key (the OWASP minimum, so it is cheap enough for a Raspberry Pi or a NAS).
- Stored as a PHC string (`$argon2id$v=19$m=19456,t=2,p=1$<salt>$<hash>`), so the parameters can
  be raised later. A successful login with older parameters re-hashes the password.
- Compared in constant time. An unknown username is still hashed against a dummy hash, so a login
  takes as long whether or not the user exists.
- Changing your password needs the current one. It signs out all your other sessions.

## Web UI sessions

- `POST /api/v1/auth/login` with `{ username, password }` creates a session and sets the cookie
  `musicd_session`: 32 random bytes, base64url-encoded, with `HttpOnly`, `SameSite=Lax` and `Path=/`.
  musicd serves plain HTTP, so the cookie gets `Secure` only when a reverse proxy sends
  `X-Forwarded-Proto: https`. A forged header can only stop that client's own cookie from being sent, so the proxy need not be trusted.
- The database stores only the SHA-256 of the token, so a copy of the database cannot be used to log in.
- A session expires after **30 days without use**. `last_seen_at` is written at most once an hour.
  There is no "remember me" choice.
- `POST /api/v1/auth/logout` deletes the current session. The account page lists sessions (device,
  IP, last used) and can sign any of them out.
- Sessions are server-side, not JWTs: there is one server and it already has a database, and
  revoking a session must take effect at once.

### Cross-site requests

Cookies alone would let another site make a logged-in browser send requests. For requests
authenticated by cookie:

- Every method except `GET`, `HEAD` and `OPTIONS` is refused with `403` unless `Sec-Fetch-Site` is
  `same-origin` or `none`. Browsers that do not send that header must send an `Origin` whose host
  matches `Host`.
- The WebSocket upgrade checks `Origin` the same way. The dev-server patterns for `localhost`
  stay as they are.

Requests that carry `Authorization: Bearer` are not affected, because browsers never attach that header on their own.

## API tokens

- For scripts and other tools: `Authorization: Bearer musicd_<43 base64url chars>` (32 random bytes).
  The `musicd_` prefix makes leaked tokens easy to find with secret scanners.
- The token is shown once, when it is created. The database stores its SHA-256, a name, the
  creation time and the last-used time.
- A token acts as its user, with the user's role. Tokens are listed and revoked on the account page.
- A token can also be used as an OpenSubsonic `apiKey` (see below).

## OpenSubsonic

The Subsonic token login sends `t = md5(password + salt)`, so the server needs the password in
plain text, which argon2id hashes cannot give. Subsonic apps therefore never use the account password.
Each user creates credentials for them on the account page instead:

- **App passwords**, for apps that only support username and password (Substreamer, most older apps).
  musicd generates them (20 random characters, shown once) and names them after the app. The app
  logs in with the account's username and the app password, as `p=`, `p=enc:…` or `t` plus `s`.
  musicd tries each of the user's app passwords, so a user can have one per app and revoke one
  without affecting the others.
- **API tokens** as `apiKey=`, for apps that support the OpenSubsonic
  `apiKeyAuthentication` extension.

App passwords are stored encrypted with AES-256-GCM. The key is in `<data_dir>/secret.key` (32
random bytes, mode `0600`, created on first start). A copied database alone does not reveal them.
Anyone who can read the whole data directory can, which is no worse than what they could already
read there.

Calls without valid credentials get the Subsonic errors that `/rest` returns today (`40` wrong
credentials, `44` invalid API key).

With `auth.enabled: false`, `subsonic.username`, `subsonic.password` and `subsonic.api_key` work
as today. With it on, they are ignored with a warning at startup, and `subsonic.enabled` no longer
requires them.

## First user and recovery

- **Setup page:** with auth on and no users yet, `GET /api/v1/auth/status` returns
  `{ "setup": true }`, every other API call returns `401` with the code `setup_required`, and the web UI shows a
  "Create the admin account" page. `POST /api/v1/auth/setup` creates the first admin and logs in.
  It answers only requests from private (RFC 1918, loopback, link-local or ULA) addresses, and only while there are no users.
- **CLI**, which writes to the database directly and works while the server runs, including in a container with `docker exec`:

  ```sh
  musicd user add <name> [--admin]    # prompts for the password twice
  musicd user passwd <name>           # sets a new password and signs out all sessions
  musicd user list
  musicd user delete <name>
  ```

  Without a terminal, the password is read from the first line of standard input. The commands load
  the same config as the server, so `--config`, `--data` and `MUSICD_*` apply.

  The current CLI takes flags only. A first argument of `user` switches to these subcommands.
- The last admin cannot be deleted or made a plain user.
- As a last resort, `auth.enabled: false` turns logins off without touching the accounts.

## Failed logins

Failed logins are counted in memory, per source IP and per username, over a 15-minute window.
After 10 failures, that IP or username gets `429` with `Retry-After` until the window passes. Successful
logins do not reset another IP's count. The same limits apply to the web login, the setup endpoint and `/rest` logins.
Failures are logged at `warn` with the username and IP, never the password.

## Data model

The `user` table from the first migration is not used yet, so migration `00006_auth.sql` replaces it.
`session` is taken by playback sessions, so login sessions are `login_session`.

```sql
CREATE TABLE user (
  id INTEGER PRIMARY KEY,
  username TEXT NOT NULL UNIQUE COLLATE NOCASE,
  password_hash TEXT NOT NULL,                -- argon2id PHC string
  is_admin INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  password_changed_at INTEGER NOT NULL
);
CREATE TABLE login_session (
  token_hash BLOB PRIMARY KEY,                -- SHA-256 of the cookie value
  user_id INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL, last_seen_at INTEGER NOT NULL,
  user_agent TEXT, ip TEXT
);
CREATE TABLE api_token (
  id INTEGER PRIMARY KEY,
  token_hash BLOB NOT NULL UNIQUE,            -- SHA-256 of the token
  user_id INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  name TEXT NOT NULL, created_at INTEGER NOT NULL, last_used_at INTEGER
);
CREATE TABLE app_password (
  id INTEGER PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  secret BLOB NOT NULL,                       -- AES-256-GCM: nonce || ciphertext
  created_at INTEGER NOT NULL, last_used_at INTEGER
);
```

Expired sessions are deleted at startup and once a day.

## API

All under `/api/v1`. Errors use the usual shape: `401 unauthorized`, `401 setup_required`,
`403 forbidden` (wrong role or cross-site request) and `429 too_many_attempts`.

| Method | Path | Who | Notes |
|---|---|---|---|
| GET | `/auth/status` | anyone | `{ enabled, setup, user? }`. The web UI calls it on load |
| POST | `/auth/setup` | anyone, LAN, no users yet | `{ username, password }` → creates an admin and a session |
| POST | `/auth/login` | anyone | `{ username, password }` → `204`, sets the cookie |
| POST | `/auth/logout` | logged in | Deletes the current session |
| GET/PUT | `/me` | logged in | `PUT /me/password` with `{ current, new }` |
| GET/DELETE | `/me/sessions`, `/me/sessions/{id}` | logged in | `id` is a short prefix of the token hash |
| GET/POST/DELETE | `/me/tokens`, `/me/tokens/{id}` | logged in | `POST { name }` returns the token once |
| GET/POST/DELETE | `/me/app-passwords`, `/me/app-passwords/{id}` | logged in | `POST { name }` returns the password once |
| GET/POST | `/users` | admin | `POST { username, password, admin }` |
| PUT/DELETE | `/users/{id}` | admin | Rename, reset the password, change the role. Refuses to remove the last admin |

The existing admin endpoints (`/scan` writes, `PUT /settings`, `/system`) need the admin role.
Everything else needs any logged-in user. These replace the placeholder `/users` and `/tokens`
rows in API.md, and `api/openapi.yaml` gains the new endpoints.

## Web UI

- A login page and a first-run setup page, outside the normal layout.
- On load, the app calls `/auth/status`. Any `401` from the API or the WebSocket sends the user to the
  login page and returns them to where they were afterwards.
- An **Account** page: change password, sessions, API tokens and app passwords, with a copy button
  and a "shown only once" warning for new secrets.
- A **Users** page for admins.
- The top bar shows who is logged in and a sign-out item. Admin-only controls are hidden from plain users.

## Implementation order

1. Migration, password hashing, the store layer and the `musicd user` CLI, with tests.
2. Middleware for `/api/v1` and the WebSocket (session cookie, bearer token, roles, cross-site check),
   `/auth/*` and `/me/*`. Tests run the existing REST suite with auth both on and off.
3. App passwords and tokens in `/rest`. Tests cover each login method, and a known-good
   `t`/`s` pair from the Subsonic spec.
4. Web UI: login, setup, account and users pages.
5. Docs: API.md, DATA_MODEL.md, PROTOCOLS.md, ARCHITECTURE.md (Security), the user guide and the changelog.

Each step leaves `auth.enabled: false` working as today, so the steps can be merged one at a time.

## Open questions

- **Per-user data.** Stars, ratings, play history and playlists stay shared. Making them per-user
  would add a `user_id` to those tables and change which user a Subsonic scrobble is counted for.
  Better decided after people have used multiple accounts.
- **Players and users.** Any logged-in user can control any player. Restricting players per user is
  possible later, but it is unclear whether a household wants it.
- **Signed stream URLs.** `/stream` and `/art` could take a short-lived signature in the URL, so
  they stay usable by renderers without being open to anyone on the LAN. That needs care, because
  renderers keep URLs for a long time (gapless next-track URLs, restarts that resume playback).
