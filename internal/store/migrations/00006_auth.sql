-- +goose Up
-- User accounts and logins (docs/AUTH.md). The user table from the first migration was never
-- used (no code ever wrote to it), so it is replaced rather than altered: SQLite cannot drop its
-- UNIQUE subsonic_api_key column. Login sessions are login_session because session holds playback sessions.
DROP TABLE user;
CREATE TABLE user (
  id INTEGER PRIMARY KEY,
  username TEXT NOT NULL,                     -- NFC, as typed
  username_key TEXT NOT NULL UNIQUE,          -- Unicode case-folded username, for uniqueness and lookups
  password_hash TEXT NOT NULL,                -- argon2id PHC string
  is_admin INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  password_changed_at INTEGER NOT NULL        -- when the password last changed (not when it was re-hashed)
);
-- Web UI sessions, managed by SCS (github.com/alexedwards/scs). The key is the SHA-256 of the
-- cookie value, base64url-encoded, so a copy of the database cannot be used to log in.
CREATE TABLE login_session (
  token_hash TEXT PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  data BLOB NOT NULL,                         -- SCS session data (gob, keys sorted)
  expiry INTEGER NOT NULL,                    -- the earlier of the idle and the absolute deadline
  created_at INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  user_agent TEXT NOT NULL,                   -- user_id, user_agent and ip are copied out of data
  ip TEXT NOT NULL
);
CREATE INDEX login_session_user ON login_session(user_id);
CREATE INDEX login_session_expiry ON login_session(expiry);
CREATE TABLE api_token (
  id INTEGER PRIMARY KEY,
  token_hash BLOB NOT NULL UNIQUE,            -- SHA-256 of the token
  user_id INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  last_used_at INTEGER
);
CREATE INDEX api_token_user ON api_token(user_id);
CREATE TABLE app_password (
  id INTEGER PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  secret BLOB NOT NULL,                       -- AES-256-GCM: nonce || ciphertext
  created_at INTEGER NOT NULL,
  last_used_at INTEGER
);
CREATE INDEX app_password_user ON app_password(user_id);

-- +goose Down
DROP TABLE app_password;
DROP TABLE api_token;
DROP TABLE login_session;
DROP TABLE user;
CREATE TABLE user (
  id INTEGER PRIMARY KEY, username TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL,
  is_admin INTEGER NOT NULL DEFAULT 0, subsonic_api_key TEXT UNIQUE, created_at INTEGER NOT NULL
);
