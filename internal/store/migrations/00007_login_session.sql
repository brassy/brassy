-- +goose Up
-- Login sessions without SCS (docs/AUTH.md, "Sessions"): one row per session with its own ID, and
-- the idle timeout checked against last_seen_at. Existing sessions are dropped; users log in again.
DROP TABLE login_session;
CREATE TABLE login_session (
  id INTEGER PRIMARY KEY,
  token_hash BLOB NOT NULL UNIQUE,            -- SHA-256 of the cookie value
  user_id INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,              -- written at most once an hour; the idle timeout counts from it
  expires_at INTEGER NOT NULL,                -- created_at + the absolute lifetime
  user_agent TEXT NOT NULL,
  ip TEXT NOT NULL
);
CREATE INDEX login_session_user ON login_session(user_id);

-- +goose Down
DROP TABLE login_session;
CREATE TABLE login_session (
  token_hash TEXT PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  data BLOB NOT NULL,
  expiry INTEGER NOT NULL,
  created_at INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  user_agent TEXT NOT NULL,
  ip TEXT NOT NULL
);
CREATE INDEX login_session_user ON login_session(user_id);
CREATE INDEX login_session_expiry ON login_session(expiry);
