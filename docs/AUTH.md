# Authentication

Status: **implemented.** Logins are off by default. This file is the reference
for user accounts and logins when `auth.enabled` is on. [API.md](API.md),
[DATA_MODEL.md](DATA_MODEL.md) and [PROTOCOLS.md](PROTOCOLS.md) cover the
endpoints, tables and Subsonic details.

## Turning logins on

1. Set `auth.enabled: true` in `config.yaml` (or `BRASSY_AUTH__ENABLED=true`)
   and restart Brassy.
2. Open the web UI. It shows the setup page, which asks for the **setup code**
   that Brassy writes to its log at start (`docker logs brassyd` in a
   container). Enter it, then choose the admin's username and password. Or
   create the admin on the server instead: `brassyd user add <name> --admin`.
3. Add accounts for other people on the **Users** page, or with
   `brassyd user add <name>`.
4. Subsonic apps (Symfonium, Substreamer, Feishin): create an **app password**
   for each app on the **Account** page and log in with your username and that
   app password. The `subsonic.username`, `subsonic.password` and
   `subsonic.api_key` settings are ignored once logins are on.
5. Scripts and apps that take an API key: create an **API token** on the Account
   page and send it as `Authorization: Bearer <token>`, or as `apiKey` to
   `/rest`.

Network players need nothing: UPnP renderers, Slimproto players and the WiiM
Home app keep working without a login (see
[What needs a login](#what-needs-a-login)). Behind a reverse proxy, set
`http.trusted_proxies` (see
[Client IP behind a reverse proxy](#client-ip-behind-a-reverse-proxy)), and use
TLS for access from outside the home network ([Plain HTTP](#plain-http)). A
forgotten password is reset by an admin on the Users page, or with
`brassyd user passwd <name>`.

## Goals

- Stop anyone on the network from using the web UI, the REST API and the
  OpenSubsonic API without logging in.
- Keep every network player working: UPnP renderers, Slimproto players and the
  WiiM Home app cannot log in.
- Upgrading must not lock anyone out. `auth.enabled` stays `false` by default,
  and with it off, Brassy behaves exactly as it does today.
- Recovering from a forgotten password must not need SQL.
- Use maintained libraries where they fit instead of writing our own:
  `golang.org/x/crypto` (argon2id) and `golang.org/x/term` (hidden password
  prompt), both BSD-3-Clause from the Go team, and `golang.org/x/time/rate`
  (BSD-3-Clause) with `github.com/hashicorp/golang-lru/v2` (MPL-2.0) for the
  login limits. Frameworks such as Authboss were considered and left out: they
  are built around email sign-up and recovery and server-rendered pages, and do
  not cover Subsonic app passwords. Sessions use no library either (see
  [Web UI sessions](#web-ui-sessions)).

Not goals for now: OIDC, LDAP, logins via a reverse proxy's auth header,
per-user libraries, and per-user stars, ratings, history and playlists (see
[Open questions](#open-questions)).

## What needs a login

| Surface                                                                                     | With `auth.enabled: true`                                                                                                                     |
| ------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------- |
| Web UI (`/`, static files)                                                                  | The HTML and JS load without a login, so the login page can render. All data comes from `/api/v1`                                             |
| REST API `/api/v1/*`                                                                        | Session cookie or API token, except `/auth/login`, `/auth/setup` and `/auth/status`                                                           |
| WebSocket `/api/v1/events`                                                                  | Session cookie or API token, checked on upgrade and while the stream is open (see [Web UI sessions](#web-ui-sessions))                        |
| OpenSubsonic `/rest/*`                                                                      | App password or API token (see [OpenSubsonic](#opensubsonic))                                                                                 |
| `/stream/{id}`, `/art/{id}`                                                                 | **Open**, with `lan_only` as today. Renderers and the browser's `<audio>` element cannot send credentials                                     |
| UPnP (MediaServer `/upnp/ms/desc.xml` and `/upnp/ms/ctl/*`, GENA callbacks `/upnp/event/*`) | **Open**, with `lan_only` (MediaServer HTTP and SSDP, and the renderers' event callbacks). Control points and renderers have no way to log in |
| Slimproto (`/jsonrpc.js`, `/music/{id}/{file}`, TCP and UDP 3483, TCP 9090)                 | **Open**, with `lan_only`. The WiiM Home app and players cannot log in                                                                        |
| `/healthz`                                                                                  | **Open**                                                                                                                                      |

Anyone on the LAN can therefore still browse the library over UPnP and stream a
track whose ID they know. That is inherent in the protocols.
`upnp.mediaserver: false` turns off browsing over UPnP.

## Users and roles

There are two roles:

- **admin:** everything, including settings, scans, users and other users'
  sessions and tokens.
- **user:** browse, search, play on any player, manage the queue, star and rate,
  manage playlists, and manage their own password, sessions, tokens and app
  passwords.

The library, stars, ratings, play history and playlists are shared by all users,
as they are today. Roles control what someone may change, not what they see.

Usernames are 1–64 characters and case-insensitive. They are stored
NFC-normalized as typed, and compared through `username_key`: the Unicode case
folding of the NFC form, computed in Go, because SQLite's `COLLATE NOCASE` folds
only ASCII (it would let "Zoé" and "ZOÉ" be two accounts). Names of API tokens
and app passwords are 1–100 characters; longer ones are refused, not cut.

Passwords are 8–1024 characters (counted after NFC normalization), with no
composition rules. A password is refused if it equals the username or appears on
a built-in list of common passwords (a few thousand entries from a permissively
licensed list on the [LICENSING.md](LICENSING.md) allowlist, embedded in the
binary). NIST SP 800-63B rev. 4 asks for at least 15 characters when a password
is the only factor. Brassy keeps 8 on purpose: it is a home server on a LAN with
rate-limited logins, and long minimums mostly lead to passwords written on a
note next to the NAS.

## Passwords

- Hashed with **argon2id**: memory 19 MiB, 2 iterations, parallelism 1, a
  16-byte random salt and a 32-byte key (the OWASP minimum, so it is cheap
  enough for a Raspberry Pi or a NAS).
- Stored as a PHC string (`$argon2id$v=19$m=19456,t=2,p=1$<salt>$<hash>`), so
  the parameters can be raised later. A successful login with older parameters
  re-hashes the password.
- Compared in constant time. An unknown username is still hashed against a dummy
  hash made with the current parameters, so a login takes as long whether or not
  the user exists.
- At most `GOMAXPROCS` hashes run at once; further logins wait their turn (and
  give up when the request is cancelled). Without the cap, 100 parallel logins
  would need about 2 GB of memory.
- Changing your password needs the current one. It signs out all your other
  sessions.

## Web UI sessions

Sessions are rows in the `login_session` table, built like API tokens. There is
no session library such as SCS: Brassy keeps three fixed values per session and
needs them as columns, and fitting a general session store to that takes more
code than the sessions themselves.

- `POST /api/v1/auth/login` with `{ username, password }` creates a session and
  sets the cookie `brassy_session`: 32 random bytes, base64url-encoded, with
  `HttpOnly`, `SameSite=Lax` and `Path=/`. Brassy serves plain HTTP, so the
  cookie gets `Secure` only when a proxy listed in `http.trusted_proxies` sends
  `X-Forwarded-Proto: https`. The header is believed from the same proxies as
  `X-Forwarded-For`, so one setting covers both: behind an HTTPS proxy, list it.
- The database stores only the SHA-256 of the token, so a copy of the database
  cannot be used to log in.
- A session expires after **30 days without use**, and in any case **1 year
  after login**. Both are checked on the server: `last_seen_at` is written at
  most once an hour, so ordinary requests do not each write to the database, and
  the cookie itself is set once, at login, to last a year. There is no "remember
  me" choice.
- A login always creates a new session, and ends the one the request came with,
  if any, so a token planted in the browser is never promoted.
- Each session stores its user, the user agent and the IP at login, so a user's
  sessions can be listed and signed out.
- Sessions are looked up only for `/api/v1` and its WebSocket; `/stream`,
  `/art`, UPnP, Slimproto and `/rest` never see them.
- `POST /api/v1/auth/logout` deletes the current session. The account page lists
  sessions (device, IP, last used) and can sign any of them out.
- Sessions are server-side, not JWTs: there is one server and it already has a
  database, and revoking a session must take effect at once.
- An open event stream ends when the session or API token it was opened with is
  revoked: at once when that happens through the server, and within about 30
  seconds when it is done with `brassyd user`. A client that has stopped reading
  can delay this by about 10 seconds. An open stream counts as use, so a session
  does not go idle while a tab is open; the 1-year limit still applies.

### Cross-site requests

Cookies alone would let another site make a logged-in browser send requests.
Another site could also log a browser into an account of its choosing, or submit
the setup form. So, for every request to `/api/v1`, logged in or not:

- Every method except `GET`, `HEAD` and `OPTIONS` is refused with `403` unless
  `Sec-Fetch-Site` is `same-origin` or `none`. Browsers that do not send that
  header must send an `Origin` whose host matches `Host`. Requests with neither
  header come from non-browser clients and are allowed. This is what Go's
  `http.CrossOriginProtection` (added in Go 1.25) does, so Brassy uses it rather
  than its own check. The Vite dev server proxies with the browser's `Host`
  header unchanged, so its requests are same-origin and need no exception.
- The WebSocket upgrade is a `GET`, which `http.CrossOriginProtection` always
  lets through. Its check is `websocket.Accept`'s own: the `Origin` host must
  equal the `Host` header. With logins off, localhost origins on any port are
  also let in, as before; with logins on they are not, since any page served
  from localhost could otherwise use the session cookie. The Vite dev server
  passes because it keeps the browser's `Host` header (checked: `101` for its
  own origin, `403` for another localhost port).
- `GET` handlers never change state, so the check above is enough.

Requests that carry `Authorization: Bearer` are not affected, because browsers
never attach that header on their own.

All of this applies only with `auth.enabled: true`; with it off, `/api/v1`
answers as before.

### Response headers

Every JSON response from `/api/v1` carries `Cache-Control: no-store`, and with
logins on every `/api/v1` response does (including the playlist export). With
logins on, every web UI and API response also carries
`Content-Security-Policy: frame-ancestors 'none'` and `X-Frame-Options: DENY`,
so no other site can show the UI inside a frame and trick a user into clicking
through it. With logins off they are not sent, so the UI can still be embedded
(for example as a dashboard panel).

### Plain HTTP

Brassy serves plain HTTP. Without a TLS reverse proxy in front, passwords,
session cookies and Subsonic credentials cross the LAN in clear text, readable
by anyone who can capture the traffic. For access from outside the home network,
use a reverse proxy with TLS.

## API tokens

- For scripts and other tools:
  `Authorization: Bearer brassy_<43 base64url chars>` (32 random bytes). The
  `brassy_` prefix makes leaked tokens easy to find with secret scanners.
- The token is shown once, when it is created. The database stores its SHA-256,
  a name, the creation time and the last-used time.
- A token acts as its user, with the user's role. Tokens are listed and revoked
  on the account page.
- A token can also be used as an OpenSubsonic `apiKey` (see below).

## OpenSubsonic

The Subsonic token login sends `t = md5(password + salt)`, so the server needs
the password in plain text, which argon2id hashes cannot give. Subsonic apps
therefore never use the account password. Each user creates credentials for them
on the account page instead:

- **App passwords**, for apps that only support username and password
  (Substreamer, most older apps). Brassy generates them (20 random characters,
  shown once) and names them after the app. The app logs in with the account's
  username and the app password, as `p=`, `p=enc:…` or `t` plus `s`. Brassy
  tries each of the user's app passwords, so a user can have one per app and
  revoke one without affecting the others.
- **API tokens** as `apiKey=`, for apps that support the OpenSubsonic
  `apiKeyAuthentication` extension.

App passwords are stored encrypted with AES-256-GCM, with a random 96-bit nonce
per value. The additional authenticated data is the user ID and the row ID, so
an encrypted value copied into another row or another user's row fails to
decrypt. The key is in `<data_dir>/secret.key` (32 random bytes, mode `0600`,
created on first start). A copied database alone does not reveal them. Anyone
who can read the whole data directory can, which is no worse than what they
could already read there.

`secret.key` must be backed up together with the database. If it is lost, Brassy
creates a new key, every app password stops working, and users have to create
new ones. Accounts, sessions and API tokens are not affected. Brassy logs a
warning at startup when it creates a key while app passwords exist, and once per
run for each app password that does not decrypt (by its ID and the user ID, not
the username).

The key is created with an exclusive create, so an existing key is never
replaced. Running two servers on one data directory is not supported: if two
start at the same moment, the second one may fail to start with an error about
`secret.key`, and starting it again works.

Subsonic credentials arrive in the query string (`p`, `t`, `s`, `apiKey`).
Request logs record only the path, never the query string, so they never contain
credentials.

Calls without valid credentials get the Subsonic errors `40` (wrong username or
password) and `44` (invalid API key). The account's own password never works on
`/rest`. Each successful login with an app password records when it was last
used, at most once an hour. All secrets are compared in constant time.

Roles apply as on `/api/v1`: `getUser` reports `adminRole` and `settingsRole`
from the account, and `startScan` needs the admin role (error `50` otherwise).
Playlists are shared by all users, so each app sees them as owned by the user
who logged in.

With `auth.enabled: false`, `subsonic.username`, `subsonic.password` and
`subsonic.api_key` work as today. With it on, they are ignored with a warning at
startup, and `subsonic.enabled` no longer requires them.

## First user and recovery

- **Setup page:** with auth on and no users yet, `GET /api/v1/auth/status`
  returns `{ "setup": true }`, every other API call returns `401` with the code
  `setup_required`, and the web UI shows a "Create the admin account" page.
  `POST /api/v1/auth/setup` creates the first admin and logs in. It answers only
  while there are no users, and only with the **setup code**: while there are no
  users, Brassy generates a code at each start (8 characters from an unambiguous
  alphabet, kept in memory only) and logs it at `warn`, together with the setup
  URL. The setup page asks for the code; case and spaces do not matter. A wrong
  code counts as a failed login. This keeps the setup page from being claimed by
  someone else first: through a reverse proxy, where every request comes from
  the proxy's address, or by a web page using DNS rebinding to reach Brassy
  under its own domain name. The check for "no users" and the insert run in one
  transaction, so two setup requests cannot both succeed.
- **CLI**, which writes to the database directly and works while the server
  runs, including in a container with `docker exec`:

  ```sh
  brassyd user add <name> [--admin]    # prompts for the password twice
  brassyd user passwd <name>           # sets a new password and signs out all sessions
  brassyd user list
  brassyd user delete <name>
  ```

  Without a terminal, the password is read from the first line of standard
  input. The commands load the same config as the server, so `--config`,
  `--data` and `BRASSY_*` apply.

  The server takes flags only; the one positional argument is `user`, which
  switches to these subcommands. `--config` and `--data` work before or after it
  (`brassyd --config x user list`). The CLI never creates `secret.key`; only the
  server does, so a `docker exec` as another user cannot leave a key file the
  server cannot read.

  The CLI never migrates an existing database, because a server may be running
  on it. If the database's schema version differs from the binary's, it stops
  with an error that says to use the `brassyd` binary of the running server. A
  database that does not exist yet, or an empty file, is created and migrated.

- The last admin cannot be deleted or made a plain user.
- As a last resort, `auth.enabled: false` turns logins off without touching the
  accounts.

## Failed logins

Failed logins are counted in memory (`golang.org/x/time/rate` token buckets),
with two limits:

- **Per source IP and username:** 10 failures, refilling over 15 minutes. After
  10 failures in a row, that IP gets `429` with `Retry-After` for that username,
  and one more attempt every 90 s.
- **Per source IP:** 50 failures across all usernames, refilling over 15 minutes
  (one attempt every 18 s once used up). Then that IP gets `429` for every
  login.

Usernames are compared case-folded here too, so `BOB` and `bob` share a count.
Changing your password with a wrong current password counts as a failed login. A
right current password or setup code resets the count, as a successful login
does, even if the new password is then refused. IPv6 clients are counted by
their /64, since one host usually has a whole /64 and could otherwise use a new
address for each attempt. The limiter holds at most 50,000 counts (an LRU cache,
`github.com/hashicorp/golang-lru/v2`); when full, it drops the count that failed
least recently.

There is deliberately no limit per username alone. It would let anyone lock a
user out by failing logins under their name, and for `/rest` it would break apps
that are already working, because Subsonic apps send their credentials with
every request. Requests from an IP that is not over a limit are never refused,
and a successful login resets the count for that IP and username.

An attempt is refused at once when a limit is already used up. Otherwise its
password, setup code or API key is checked, and only then is the attempt
counted, so attempts sent in parallel cannot get past the limit. If others have
used up the limit in the meantime, the web login, the setup endpoint and the
password change answer `429` even when the password or code was right: nobody is
logged in, and no account or password changes. On `/rest`, a right login is
still let in, since app passwords and API keys are long and random, and apps
send many requests at once. A login that is settled after the limit was used up,
right or wrong, counts against neither limit and resets nothing.

The same limits, and the same counts, apply to the web login, the setup
endpoint, the password change and `/rest` logins. On `/rest`, a client over a
limit gets the Subsonic error `0` with "Too many failed logins; try again in N
seconds". A wrong API key counts under the empty username, so an IP gets 10 of
them; a right one resets nothing. Failures are logged at `warn` with the IP and
whether the username exists, never the password or the username itself (people
sometimes type their password into the username field).

### Client IP behind a reverse proxy

Behind a reverse proxy, every request comes from the proxy's address, so one
attacker could use up the per-IP limit for everyone. `http.trusted_proxies` (a
list of IPs or CIDRs, empty by default) names the proxies. Only for requests
from those addresses does Brassy take the client IP from `X-Forwarded-For`: the
rightmost address that is not itself a trusted proxy. If every address is a
trusted proxy, the client's own entry cannot be told apart from ones it made up,
so the proxy's address is used. `X-Forwarded-Proto` is believed from the same
proxies. The same client IP is used for rate limits, the session list and logs.
`lan_only` keeps checking the direct peer address, as it does today.

## Data model

The `user` table from the first migration was never written to, so migration
`00006_auth.sql` drops and recreates it rather than altering it (SQLite cannot
drop its `UNIQUE subsonic_api_key` column). `session` is taken by playback
sessions, so login sessions are `login_session`. Migration
`00007_login_session.sql` recreates `login_session` in its current form;
existing sessions are dropped, so everyone logs in again once.

```sql
CREATE TABLE user (
  id INTEGER PRIMARY KEY,
  username TEXT NOT NULL,                     -- NFC, as typed
  username_key TEXT NOT NULL UNIQUE,          -- Unicode case-folded username, for uniqueness and lookups
  password_hash TEXT NOT NULL,                -- argon2id PHC string
  is_admin INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  password_changed_at INTEGER NOT NULL        -- when the password last changed (not when it was re-hashed)
);
CREATE TABLE login_session (
  id INTEGER PRIMARY KEY,
  token_hash BLOB NOT NULL UNIQUE,            -- SHA-256 of the cookie value
  user_id INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,              -- written at most once an hour; the idle timeout counts from it
  expires_at INTEGER NOT NULL,                -- created_at + 1 year
  user_agent TEXT NOT NULL, ip TEXT NOT NULL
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

All under `/api/v1`. Errors use the usual shape: `401 unauthorized`,
`401 setup_required`, `403 forbidden` (wrong role or cross-site request) and
`429 too_many_attempts`.

| Method          | Path                                          | Who                                      | Notes                                                                                                                                                                                                                                                                                   |
| --------------- | --------------------------------------------- | ---------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| GET             | `/auth/status`                                | anyone                                   | `{ enabled, setup, user? }`. The web UI calls it on load                                                                                                                                                                                                                                |
| POST            | `/auth/setup`                                 | anyone with the setup code, no users yet | `{ code, username, password }` → the new admin; also logs in                                                                                                                                                                                                                            |
| POST            | `/auth/login`                                 | anyone                                   | `{ username, password }` → `204`, sets the cookie                                                                                                                                                                                                                                       |
| POST            | `/auth/logout`                                | anyone                                   | Ends the current session, if any → `204`                                                                                                                                                                                                                                                |
| GET             | `/me`                                         | logged in                                | The logged-in user                                                                                                                                                                                                                                                                      |
| PUT             | `/me/password`                                | logged in                                | `{ current, new }` → `204`. A wrong current password is `403 wrong_password`, not `401`, because the web UI takes any `401` to mean it is logged out. Through an API token, no session is kept                                                                                          |
| GET/DELETE      | `/me/sessions`, `/me/sessions/{id}`           | logged in                                | `current` marks the session in use                                                                                                                                                                                                                                                      |
| GET/POST/DELETE | `/me/tokens`, `/me/tokens/{id}`               | logged in                                | `POST { name }` → `201` with `secret`, shown only then                                                                                                                                                                                                                                  |
| GET/POST/DELETE | `/me/app-passwords`, `/me/app-passwords/{id}` | logged in                                | `POST { name }` → `201` with `secret`, shown only then                                                                                                                                                                                                                                  |
| GET/POST        | `/users`                                      | admin                                    | `POST { username, password, admin }` → `201`                                                                                                                                                                                                                                            |
| PUT/DELETE      | `/users/{id}`                                 | admin                                    | `PUT { username?, password?, admin? }`: applied in one transaction, all or nothing. A new password signs the user out everywhere, except the admin's own session when they reset their own password from the web UI (through a token, none is kept). The last admin is `409 last_admin` |

Lists are `{ "items": [...] }`. The existing admin endpoints (`POST /scan`,
`PUT /settings`, `PATCH /roots/{id}`, `GET /system`) need the admin role.
Everything else needs any logged-in user. With logins off, `/auth/status`
answers `{ "enabled": false }` and the other routes above answer
`404 auth_disabled`. Requests with an invalid API token get `401` at once; they
do not fall back to the cookie. The endpoints are in `api/openapi.yaml` (tag
`auth`).

## Web UI

- A login page and a first-run setup page, outside the normal layout. The setup
  page asks for the setup code and says where to find it (the server log, or
  `docker logs`).
- On load, the app calls `/auth/status`. Any `401` from the API or the WebSocket
  sends the user to the login page and returns them to where they were
  afterwards.
- An **Account** page: change password, sessions, API tokens and app passwords,
  with a copy button and a "shown only once" warning for new secrets.
- A **Users** page for admins.
- The top bar shows who is logged in and links to the Account page, which has
  the sign-out button. Admin-only controls are hidden from plain users: on the
  Settings page they see the music folders and ReplayGain read-only, and no
  rescan buttons or About section.
- With logins off, the login, setup, account and users pages redirect to the
  home page.

## Open questions

- **Per-user data.** Stars, ratings, play history and playlists stay shared.
  Making them per-user would add a `user_id` to those tables and change which
  user a Subsonic scrobble is counted for. Better decided after people have used
  multiple accounts.
- **Players and users.** Any logged-in user can control any player. Restricting
  players per user is possible later, but it is unclear whether a household
  wants it.
- **Signed stream URLs.** `/stream` and `/art` could take a short-lived
  signature in the URL, so they stay usable by renderers without being open to
  anyone on the LAN. That needs care, because renderers keep URLs for a long
  time (gapless next-track URLs, restarts that resume playback).
