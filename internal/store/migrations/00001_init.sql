-- +goose Up
CREATE TABLE library_root (
  id          INTEGER PRIMARY KEY,
  path        TEXT NOT NULL UNIQUE,
  name        TEXT NOT NULL,
  enabled     INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE artwork (
  id          INTEGER PRIMARY KEY,
  hash        TEXT NOT NULL UNIQUE,      -- sha256 of image bytes
  source      TEXT NOT NULL,             -- 'embedded' | 'folder'
  path        TEXT,                      -- folder image path or track path (embedded)
  mime        TEXT NOT NULL,
  width       INTEGER, height INTEGER,
  color       TEXT                       -- dominant color (#rrggbb) for UI accents
);

CREATE TABLE artist (
  id          INTEGER PRIMARY KEY,
  name        TEXT NOT NULL,
  sort_name   TEXT NOT NULL,
  mbid        TEXT
);
CREATE UNIQUE INDEX artist_identity ON artist(name COLLATE NOCASE, IFNULL(mbid, ''));
CREATE INDEX artist_sort ON artist(sort_name COLLATE NOCASE);

CREATE TABLE album (
  id            INTEGER PRIMARY KEY,
  title         TEXT NOT NULL,
  sort_title    TEXT NOT NULL,
  album_artist  TEXT NOT NULL,
  year          INTEGER,
  original_year INTEGER,
  mbid          TEXT,
  release_group_mbid TEXT,
  compilation   INTEGER NOT NULL DEFAULT 0,
  artwork_id    INTEGER REFERENCES artwork(id) ON DELETE SET NULL,
  group_key     TEXT NOT NULL UNIQUE,
  track_count   INTEGER NOT NULL DEFAULT 0,
  disc_count    INTEGER NOT NULL DEFAULT 1,
  duration_ms   INTEGER NOT NULL DEFAULT 0,
  best_format   TEXT,
  added_at      INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);
CREATE INDEX album_sort ON album(sort_title COLLATE NOCASE);
CREATE INDEX album_added ON album(added_at);
CREATE INDEX album_year ON album(year);

CREATE TABLE album_artist (
  album_id  INTEGER NOT NULL REFERENCES album(id) ON DELETE CASCADE,
  artist_id INTEGER NOT NULL REFERENCES artist(id) ON DELETE CASCADE,
  position  INTEGER NOT NULL,
  PRIMARY KEY (album_id, artist_id)
);
CREATE INDEX album_artist_artist ON album_artist(artist_id);

CREATE TABLE track (
  id            INTEGER PRIMARY KEY,
  root_id       INTEGER NOT NULL REFERENCES library_root(id) ON DELETE CASCADE,
  path          TEXT NOT NULL UNIQUE,
  rel_dir       TEXT NOT NULL,
  size          INTEGER NOT NULL,
  mtime         INTEGER NOT NULL,
  album_id      INTEGER REFERENCES album(id) ON DELETE SET NULL,
  title         TEXT NOT NULL,
  artist        TEXT NOT NULL,
  track_no      INTEGER, disc_no INTEGER,
  year          INTEGER,
  duration_ms   INTEGER NOT NULL,
  codec         TEXT NOT NULL,
  container     TEXT NOT NULL,
  mime          TEXT NOT NULL,
  sample_rate   INTEGER, bit_depth INTEGER, channels INTEGER,
  bitrate       INTEGER,
  lossless      INTEGER NOT NULL,
  rg_track_gain REAL, rg_track_peak REAL, rg_album_gain REAL, rg_album_peak REAL,
  mbid          TEXT,
  artwork_id    INTEGER REFERENCES artwork(id) ON DELETE SET NULL,
  lyrics        TEXT,
  added_at      INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);
CREATE INDEX track_album ON track(album_id, disc_no, track_no);
CREATE INDEX track_dir   ON track(root_id, rel_dir);
CREATE INDEX track_added ON track(added_at);

CREATE TABLE track_artist (
  track_id  INTEGER NOT NULL REFERENCES track(id) ON DELETE CASCADE,
  artist_id INTEGER NOT NULL REFERENCES artist(id) ON DELETE CASCADE,
  role      TEXT NOT NULL DEFAULT 'artist',
  position  INTEGER NOT NULL,
  PRIMARY KEY (track_id, artist_id, role)
);
CREATE INDEX track_artist_artist ON track_artist(artist_id, role);

CREATE TABLE genre (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE COLLATE NOCASE);
CREATE TABLE track_genre (
  track_id INTEGER NOT NULL REFERENCES track(id) ON DELETE CASCADE,
  genre_id INTEGER NOT NULL REFERENCES genre(id) ON DELETE CASCADE,
  PRIMARY KEY (track_id, genre_id)
);
CREATE INDEX track_genre_genre ON track_genre(genre_id);

CREATE VIRTUAL TABLE track_fts  USING fts5(title, artist, album, content='', contentless_delete=1, tokenize='unicode61 remove_diacritics 2');
CREATE VIRTUAL TABLE album_fts  USING fts5(title, album_artist, content='', contentless_delete=1, tokenize='unicode61 remove_diacritics 2');
CREATE VIRTUAL TABLE artist_fts USING fts5(name, content='', contentless_delete=1, tokenize='unicode61 remove_diacritics 2');

CREATE TABLE playlist (
  id INTEGER PRIMARY KEY, name TEXT NOT NULL, comment TEXT,
  source_path TEXT,
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL
);
CREATE TABLE playlist_item (
  playlist_id INTEGER NOT NULL REFERENCES playlist(id) ON DELETE CASCADE,
  position    INTEGER NOT NULL,
  track_id    INTEGER NOT NULL REFERENCES track(id) ON DELETE CASCADE,
  PRIMARY KEY (playlist_id, position)
);

CREATE TABLE play_history (
  id INTEGER PRIMARY KEY, track_id INTEGER NOT NULL REFERENCES track(id) ON DELETE CASCADE,
  device_id TEXT, played_at INTEGER NOT NULL
);
CREATE INDEX play_history_played ON play_history(played_at);
CREATE TABLE track_stats (
  track_id INTEGER PRIMARY KEY REFERENCES track(id) ON DELETE CASCADE,
  play_count INTEGER NOT NULL DEFAULT 0, last_played INTEGER, starred_at INTEGER, rating INTEGER
);

CREATE TABLE device (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  driver     TEXT NOT NULL,
  model      TEXT, manufacturer TEXT,
  profile    TEXT,
  last_seen  INTEGER NOT NULL,
  settings   TEXT
);

CREATE TABLE session (
  device_id     TEXT PRIMARY KEY REFERENCES device(id) ON DELETE CASCADE,
  current_index INTEGER NOT NULL DEFAULT 0,
  position_ms   INTEGER NOT NULL DEFAULT 0,
  shuffle       INTEGER NOT NULL DEFAULT 0,
  repeat        TEXT NOT NULL DEFAULT 'off',
  updated_at    INTEGER NOT NULL
);
CREATE TABLE queue_item (
  device_id  TEXT NOT NULL REFERENCES session(device_id) ON DELETE CASCADE,
  position   INTEGER NOT NULL,
  track_id   INTEGER NOT NULL REFERENCES track(id) ON DELETE CASCADE,
  shuffle_pos INTEGER,
  PRIMARY KEY (device_id, position)
);

CREATE TABLE user (
  id INTEGER PRIMARY KEY, username TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL,
  is_admin INTEGER NOT NULL DEFAULT 0, subsonic_api_key TEXT UNIQUE, created_at INTEGER NOT NULL
);

CREATE TABLE kv (key TEXT PRIMARY KEY, value TEXT NOT NULL);
INSERT INTO kv (key, value) VALUES ('system_update_id', '0');

-- +goose Down
DROP TABLE kv;
DROP TABLE user;
DROP TABLE queue_item;
DROP TABLE session;
DROP TABLE device;
DROP TABLE track_stats;
DROP TABLE play_history;
DROP TABLE playlist_item;
DROP TABLE playlist;
DROP TABLE artist_fts;
DROP TABLE album_fts;
DROP TABLE track_fts;
DROP TABLE track_genre;
DROP TABLE genre;
DROP TABLE track_artist;
DROP TABLE track;
DROP TABLE album_artist;
DROP TABLE album;
DROP TABLE artist;
DROP TABLE artwork;
DROP TABLE library_root;
