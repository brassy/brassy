# Data model

The store is SQLite (via `modernc.org/sqlite`) with
`PRAGMA journal_mode=WAL; foreign_keys=ON; busy_timeout=5000`. Migrations live
in `internal/store/migrations/*.sql` (goose) and are embedded in the binary.

## Entities

```mermaid
erDiagram
  library_root ||--o{ track : contains
  album ||--o{ track : has
  artist ||--o{ album_artist : ""
  album ||--o{ album_artist : ""
  artist ||--o{ track_artist : ""
  track ||--o{ track_artist : ""
  genre ||--o{ track_genre : ""
  track ||--o{ track_genre : ""
  artwork ||--o{ album : cover
  playlist ||--o{ playlist_item : ""
  track ||--o{ playlist_item : ""
  track ||--o{ play_history : ""
  device ||--o{ session : ""
  session ||--o{ queue_item : ""
```

## Schema (current)

```sql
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
  mbid        TEXT,
  name_key    TEXT NOT NULL              -- norm(name), see "Album grouping"
);
-- NULL mbids would never collide in a plain UNIQUE constraint, so dedupe on an expression index.
-- The key is computed in Go: COLLATE NOCASE only folds ASCII, so "DŻEM" and "Dżem" would differ.
CREATE UNIQUE INDEX artist_identity ON artist(name_key, IFNULL(mbid, ''));

CREATE TABLE album (
  id            INTEGER PRIMARY KEY,
  title         TEXT NOT NULL,
  sort_title    TEXT NOT NULL,
  album_artist  TEXT NOT NULL,           -- display string, e.g. "Various Artists"
  year          INTEGER,
  original_year INTEGER,
  mbid          TEXT,                    -- MusicBrainz release id
  release_group_mbid TEXT,
  compilation   INTEGER NOT NULL DEFAULT 0,
  artwork_id    INTEGER REFERENCES artwork(id) ON DELETE SET NULL,
  group_key     TEXT NOT NULL UNIQUE,    -- see "Album grouping"
  track_count   INTEGER NOT NULL DEFAULT 0,
  disc_count    INTEGER NOT NULL DEFAULT 1,
  duration_ms   INTEGER NOT NULL DEFAULT 0,
  best_format   TEXT,                    -- e.g. "FLAC 24/96" for badges
  added_at      INTEGER NOT NULL,        -- unix seconds, min(track.added_at)
  updated_at    INTEGER NOT NULL
);

CREATE TABLE album_artist (
  album_id  INTEGER NOT NULL REFERENCES album(id) ON DELETE CASCADE,
  artist_id INTEGER NOT NULL REFERENCES artist(id) ON DELETE CASCADE,
  position  INTEGER NOT NULL,
  PRIMARY KEY (album_id, artist_id)
);

CREATE TABLE track (
  id            INTEGER PRIMARY KEY,
  root_id       INTEGER NOT NULL REFERENCES library_root(id) ON DELETE CASCADE,
  path          TEXT NOT NULL UNIQUE,    -- absolute; NFC on macOS (see below)
  rel_dir       TEXT NOT NULL,           -- relative directory, for folder browsing
  size          INTEGER NOT NULL,
  mtime         INTEGER NOT NULL,
  album_id      INTEGER REFERENCES album(id) ON DELETE SET NULL,
  title         TEXT NOT NULL,
  artist        TEXT NOT NULL,           -- display string as tagged
  track_no      INTEGER, disc_no INTEGER,
  year          INTEGER,
  duration_ms   INTEGER NOT NULL,
  codec         TEXT NOT NULL,           -- flac, mp3, aac, alac, wav, aiff, ogg, opus, dsf, ape, wv
  container     TEXT NOT NULL,
  mime          TEXT NOT NULL,
  sample_rate   INTEGER, bit_depth INTEGER, channels INTEGER,
  bitrate       INTEGER,                 -- kbps
  lossless      INTEGER NOT NULL,
  copy_level    INTEGER NOT NULL DEFAULT 0, -- see "Copies in other formats"
  rg_track_gain REAL, rg_track_peak REAL, rg_album_gain REAL, rg_album_peak REAL,
  mbid          TEXT,                    -- recording id
  artwork_id    INTEGER REFERENCES artwork(id) ON DELETE SET NULL,
  lyrics        TEXT,
  added_at      INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);
CREATE INDEX track_album ON track(album_id, disc_no, track_no);
CREATE INDEX track_dir   ON track(root_id, rel_dir);

CREATE TABLE track_artist (
  track_id  INTEGER NOT NULL REFERENCES track(id) ON DELETE CASCADE,
  artist_id INTEGER NOT NULL REFERENCES artist(id) ON DELETE CASCADE,
  role      TEXT NOT NULL DEFAULT 'artist', -- artist | composer | conductor | performer
  position  INTEGER NOT NULL,
  PRIMARY KEY (track_id, artist_id, role)
);

CREATE TABLE genre (
  id       INTEGER PRIMARY KEY,
  name     TEXT NOT NULL UNIQUE COLLATE NOCASE, -- kept from the first schema; implied by name_key
  name_key TEXT NOT NULL                        -- norm(name)
);
CREATE UNIQUE INDEX genre_key ON genre(name_key);
CREATE TABLE track_genre (
  track_id INTEGER NOT NULL REFERENCES track(id) ON DELETE CASCADE,
  genre_id INTEGER NOT NULL REFERENCES genre(id) ON DELETE CASCADE,
  PRIMARY KEY (track_id, genre_id)
);

-- Full-text search: contentless tables (rowid = entity id), only the index is stored.
-- contentless_delete=1 (SQLite >= 3.43) allows plain DELETE/REPLACE when rows change.
CREATE VIRTUAL TABLE track_fts  USING fts5(title, artist, album, content='', contentless_delete=1, tokenize='unicode61 remove_diacritics 2');
CREATE VIRTUAL TABLE album_fts  USING fts5(title, album_artist, content='', contentless_delete=1, tokenize='unicode61 remove_diacritics 2');
CREATE VIRTUAL TABLE artist_fts USING fts5(name, content='', contentless_delete=1, tokenize='unicode61 remove_diacritics 2');

CREATE TABLE playlist (
  id INTEGER PRIMARY KEY, name TEXT NOT NULL, comment TEXT,
  source_path TEXT,                       -- imported .m3u/.m3u8, NULL for user-created
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL
);
CREATE TABLE playlist_item (
  playlist_id INTEGER NOT NULL REFERENCES playlist(id) ON DELETE CASCADE,
  position    INTEGER NOT NULL,
  track_id    INTEGER NOT NULL REFERENCES track(id) ON DELETE CASCADE,
  PRIMARY KEY (playlist_id, position)
);

CREATE TABLE play_history (
  id INTEGER PRIMARY KEY AUTOINCREMENT, track_id INTEGER NOT NULL REFERENCES track(id) ON DELETE CASCADE, -- ids are never reused
  device_id TEXT, played_at INTEGER NOT NULL
);
CREATE TABLE track_stats (
  track_id INTEGER PRIMARY KEY REFERENCES track(id) ON DELETE CASCADE,
  play_count INTEGER NOT NULL DEFAULT 0, last_played INTEGER, starred_at INTEGER, rating INTEGER
);
-- Stars and ratings for albums and artists. Album play counts are summed from track_stats.
CREATE TABLE album_stats (
  album_id INTEGER PRIMARY KEY REFERENCES album(id) ON DELETE CASCADE, starred_at INTEGER, rating INTEGER
);
CREATE TABLE artist_stats (
  artist_id INTEGER PRIMARY KEY REFERENCES artist(id) ON DELETE CASCADE, starred_at INTEGER, rating INTEGER
);

CREATE TABLE device (
  id         TEXT PRIMARY KEY,          -- stable: UPnP UDN or Slimproto MAC
  name       TEXT NOT NULL,
  driver     TEXT NOT NULL,             -- upnp | slimproto | browser
  model      TEXT, manufacturer TEXT,
  profile    TEXT,                      -- device profile name
  last_seen  INTEGER NOT NULL,
  settings   TEXT                       -- JSON (preferred driver, volume limits, ...)
);

CREATE TABLE session (
  device_id     TEXT PRIMARY KEY REFERENCES device(id) ON DELETE CASCADE,
  current_index INTEGER NOT NULL DEFAULT 0,
  position_ms   INTEGER NOT NULL DEFAULT 0,
  shuffle       INTEGER NOT NULL DEFAULT 0,
  repeat        TEXT NOT NULL DEFAULT 'off', -- off | one | all
  stream_token  TEXT NOT NULL DEFAULT '',    -- `s=` in stream URLs, kept across restarts
  stream_seq    INTEGER NOT NULL DEFAULT 0,  -- last `n=` used in stream URLs
  playing       INTEGER NOT NULL DEFAULT 0,  -- was playing, or was when its player went away
  updated_at    INTEGER NOT NULL
);
CREATE TABLE queue_item (
  device_id  TEXT NOT NULL REFERENCES session(device_id) ON DELETE CASCADE,
  position   INTEGER NOT NULL,
  track_id   INTEGER NOT NULL REFERENCES track(id) ON DELETE CASCADE,
  shuffle_pos INTEGER,
  PRIMARY KEY (device_id, position)
);

-- Accounts, logins, API tokens and app passwords (migrations 00006 and 00007; see AUTH.md for details).
CREATE TABLE user (
  id INTEGER PRIMARY KEY, username TEXT NOT NULL,
  username_key TEXT NOT NULL UNIQUE,         -- Unicode case folding, computed in Go (NOCASE folds only ASCII)
  password_hash TEXT NOT NULL,               -- argon2id PHC string
  is_admin INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, password_changed_at INTEGER NOT NULL
);
CREATE TABLE login_session (               -- web UI sessions
  id INTEGER PRIMARY KEY, token_hash BLOB NOT NULL UNIQUE,
  user_id INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL, last_seen_at INTEGER NOT NULL, expires_at INTEGER NOT NULL,
  user_agent TEXT NOT NULL, ip TEXT NOT NULL
);
CREATE TABLE api_token (
  id INTEGER PRIMARY KEY, token_hash BLOB NOT NULL UNIQUE,
  user_id INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  name TEXT NOT NULL, created_at INTEGER NOT NULL, last_used_at INTEGER
);
CREATE TABLE app_password (
  id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  name TEXT NOT NULL, secret BLOB NOT NULL,  -- AES-256-GCM: nonce || ciphertext
  created_at INTEGER NOT NULL, last_used_at INTEGER
);

CREATE TABLE kv (key TEXT PRIMARY KEY, value TEXT NOT NULL); -- system_update_id, library_changed_at, mediaserver_udn, replaygain, listenbrainz (token, user, play cursor)
```

## Visible rows

A music folder whose `library_root.enabled` is 0 is switched off. Its tracks
stay in the database, with their stars, ratings, play counts, history and
playlist and queue entries, but clients don't see them. Three views
(migration 00008) define what clients see:

```sql
CREATE VIEW visible_track AS   -- tracks of enabled music folders
  SELECT t.* FROM track t JOIN library_root r ON r.id = t.root_id WHERE r.enabled = 1;
CREATE VIEW visible_album AS   -- albums with at least one visible track
  SELECT a.* FROM album a WHERE EXISTS (SELECT 1 FROM visible_track t WHERE t.album_id = a.id);
CREATE VIEW visible_artist AS  -- artists of a visible track or a visible album
  SELECT ar.* FROM artist ar
  WHERE EXISTS (SELECT 1 FROM track_artist ta JOIN visible_track t ON t.id = ta.track_id WHERE ta.artist_id = ar.id)
     OR EXISTS (SELECT 1 FROM album_artist aa JOIN visible_album a ON a.id = aa.album_id WHERE aa.artist_id = ar.id);
```

- Every read in `internal/library` goes through these views: lists, search,
  genres, decades, stats, the folder browser, stars and ratings, play history,
  the artwork of a track, album or artist, and the file a stream serves. The one
  exception is the last scan time (Subsonic's `getIndexes.lastModified`): the
  newest change of any track, or `kv.library_changed_at`, whichever is later.
  The scanner moves `library_changed_at` on, at least one second past the
  previous value, whenever it finalizes: a scan that writes or deletes tracks, a
  removed folder and a folder switched on or off. The time never moves back, so
  clients that cache the index refetch it. Looking up, starring or rating a
  hidden track, album or artist fails with "not found", and a play of a hidden
  track is not recorded. A playlist's tracks, count and duration include only
  its visible entries.
- Album aggregates (`track_count`, `duration_ms`, `year`, `artwork_id`,
  `best_format`, …) count only visible tracks that are not
  [copies](#copies-in-other-formats), so an album split between an enabled and a
  switched-off folder shows what can be played. They are recomputed when the
  scanner finalizes.
- The scanner writes, deletes and collects garbage on the base tables, so the
  rows of a switched-off folder are never removed for being hidden.
- A queue keeps the entries of a switched-off folder, shown as "(missing
  track)", and playback skips them, honouring repeat. Advancing, preloading the
  next track, Next and starting playback at an entry skip forward, and stop as
  at the end of the queue when none is left. Previous skips backward; with
  nothing playable before the current entry, it restarts at the first playable
  entry, as Previous on the first entry of a queue does. With nothing playable
  anywhere in the queue, playback stops.

## Tag mapping

| Field        | Vorbis (FLAC/OGG/Opus)                       | ID3v2 (MP3/AIFF/WAV/DSF)            | MP4 (AAC/ALAC)                               |
| ------------ | -------------------------------------------- | ----------------------------------- | -------------------------------------------- |
| title        | `TITLE`                                      | `TIT2`                              | `©nam`                                       |
| artist       | `ARTIST` (multi-valued)                      | `TPE1` (null- or `/`-separated)     | `©ART`                                       |
| album artist | `ALBUMARTIST`                                | `TPE2`                              | `aART`                                       |
| album        | `ALBUM`                                      | `TALB`                              | `©alb`                                       |
| track/disc   | `TRACKNUMBER`, `DISCNUMBER`                  | `TRCK`, `TPOS`                      | `trkn`, `disk`                               |
| year         | `DATE`, `ORIGINALDATE`                       | `TDRC`, `TDOR`                      | `©day`                                       |
| genre        | `GENRE`                                      | `TCON`                              | `©gen`                                       |
| compilation  | `COMPILATION`                                | `TCMP`                              | `cpil`                                       |
| MusicBrainz  | `MUSICBRAINZ_ALBUMID`, `MUSICBRAINZ_TRACKID` | `TXXX:MusicBrainz Album Id`, `UFID` | `----:com.apple.iTunes:MusicBrainz Album Id` |
| ReplayGain   | `REPLAYGAIN_*`                               | `TXXX:REPLAYGAIN_*`                 | `----:…:replaygain_*`                        |

Multiple artists are split on configurable separators (`;`, `feat.`, `&`).
Splitting is off by default except for true multi-value fields.

Technical info (duration, sample rate, bit depth) comes from the format headers,
not from tags:

- FLAC: the `STREAMINFO` block
- MP3: the Xing/Info/VBRI header, or the frame count as a fallback
- MP4: `mvhd`/`mdhd` plus `stsd` (`alac`/`mp4a`)
- WAV/AIFF: the `fmt `/`COMM` chunks
- Ogg (Vorbis, Opus, FLAC): the identification header and the last page's
  granule position
- DSF, DFF, WavPack and APE are not read yet (M5): the scanner skips them
  without a scan error

## Album grouping

The `group_key` is computed as follows, in order:

1. If `MUSICBRAINZ_ALBUMID` is present: `mb:<release-mbid>`.
2. Otherwise:

   ```
   tag:<norm(album_artist or "Various Artists" if compilation, else artist)>|<norm(album)>
   ```

3. Folder guard: if tracks with the same tag key come from **different top-level
   folders** and have no MBID, they are still grouped. The exception is when the
   `scan.split_albums_by_folder` setting is on, in which case `|<rel_dir>` is
   appended.

`norm()` lowercases, applies Unicode NFKC, trims whitespace and collapses
internal whitespace.

Multi-disc albums are one album whether they sit in one folder or in `CD1/`,
`CD2/` subfolders. Disc numbers come from tags. If tags don't provide them, the
folder name pattern `(?i)^(cd|disc|disk)\s*\d+` is used.

## Copies in other formats

An album bought in several formats, such as FLAC, AAC and Vorbis zips, is one
album, listed once in its best format. A **set** is one codec in one folder or
archive of the album. Sets are ranked as a whole, so a listing doesn't mix two
lossy formats: lossless first, then the highest bit depth × sample rate or, for
lossy sets, the highest average bitrate, then FLAC, then the path.

A track is a copy when a better set has the same disc and track number, the same
`norm(title)` and a length within 3 s. A track only a worse set has is listed,
and tracks without a number never count as copies. `track.copy_level` holds the
result:

| Value | Meaning                                     |
| ----- | ------------------------------------------- |
| 0     | Not a copy                                  |
| 1     | The better track is in another music folder |
| 2     | The better track is in the same one         |

- The view `listed_track` (migration 00011) is `visible_track` without copies.
  Album and artist track lists, search, genre and random lists, the track counts
  and durations, and the album aggregates read it.
- Copies stay visible elsewhere: in the folder browser, playlists, favourites,
  history and queues, by ID, and in an album's folders, file count and size.
- Only visible tracks are compared, so switching off the folder with the better
  format lists the copy. A client that browses one music folder sees level 1
  tracks there too.
- The scanner recomputes the levels with an album's aggregates. A migration that
  needs this for every album sets `kv.library_refresh`, and the next scan of the
  whole library does it and removes the key.

## Scan algorithm

```
scan(root):
  known := SELECT path, size, mtime, id FROM track WHERE root_id = ?
  seen  := set()
  for each file in WalkDir(root) where ext ∈ supported:
      seen.add(path)
      if known[path] matches (size, mtime): continue
      jobs <- path
  workers: parse(path) -> TrackInfo   (tags + tech + art hash; errors logged, file skipped)
  writer:  batch upsert 500/tx (resolve artist/genre ids, compute group_key, upsert album)
    (a track that fails is undone alone, with a scan error, and tried again on the next scan)
  delete tracks where path ∈ known − seen
    (skipped, with a scan error, when the root is missing, or empty while it has tracks or playlists)
  recompute album aggregates for touched albums; GC albums/artists/genres/artwork with no refs
  refresh FTS for touched rows; bump kv.system_update_id; emit library.changed
```

- Supported extensions: `flac mp3 m4a mp4 m4b wav aiff aif aifc ogg oga opus`
  (`meta.Extensions`).
- Skip hidden files and folders, `@eaDir` directories, the recycle folders
  `#recycle` and `$RECYCLE.BIN`, and AppleDouble `._*` files. Watching skips
  them too.
- On macOS, paths are normalized to NFC, because macOS file names are NFD and
  its file systems are normalization-insensitive. Other systems store paths as
  found, because their file systems are normalization-sensitive and the stored
  path must still open the file.
- Tag values are normalized to NFC when read, on every platform, so the same
  name written precomposed (`ż`) or decomposed (`z` + combining dot) maps to one
  artist, album and genre.
- Artists and genres are matched on `name_key = norm(name)`, so names that
  differ only in case (including non-ASCII letters) or in spacing map to one
  row. The first spelling seen is displayed.
- **Zip archives** are scanned like folders: a track stored in `Album.zip` has
  the path `<dir>/Album.zip/<entry>` and the `rel_dir` `Album.zip`, and a
  `cover.jpg`/`folder.png` inside the archive is its folder art. Only stored
  (uncompressed) entries are read, as Bandcamp writes them; compressed entries
  are reported as scan errors. Entries take the archive's modification time, so
  an unchanged archive is skipped on rescans. An archive next to a folder of the
  same name (`Album.zip` and `Album/`) has been extracted, so only the folder is
  scanned. Streams and artwork read the entry's bytes straight from the archive,
  which is never extracted or changed. Playlist exports leave these tracks out,
  since other players cannot open them.
- Files without an album tag are grouped one album per folder
  (`dir:<rootId>/<rel_dir>`), named after the folder.
- On the very first scan, `added_at` is the file's modification time, so
  "recently added" is meaningful straight away. Later scans use the time the
  file was found.
- Target performance: 50k FLAC files on an SSD in under 3 minutes on a cold
  scan, and under 10 seconds for a no-change rescan.

## Playlists

- `.m3u`/`.m3u8` files found in the music dirs are imported read-only
  (`playlist.source_path` is the file). Relative paths are resolved against the
  playlist's folder; `file://` URLs and Windows-style backslashes are accepted,
  and other URLs (streams) are skipped. Files that are not valid UTF-8 are read
  as Windows-1252. The name is `#PLAYLIST:`, or else the file name.
- Entries are matched to scanned tracks by path; entries without a track are
  left out. Playlist files are imported after the folder's tracks are written,
  rewritten only when their name or tracks change, and removed when the file is
  gone from the scanned folders. A file that can't be read, or is in a folder
  that can't be read, keeps its playlist unchanged, and so does a file in a
  [missing music folder](ARCHITECTURE.md#scanner-internalscanner), even while a
  music folder around it is scanned.
- Album playlists are skipped: a file whose entries all sit in its own folder,
  or in disc folders (`CD1`, `Disc 2`, ...) right below it, only repeats the
  album. Rippers write one per album.
- On a first scan of several music folders, a playlist file pointing into a
  folder scanned after its own picks those tracks up on the next scan.
- User playlists are stored in the DB and can be exported as `.m3u8`.
- Entries of a switched-off music folder ([Visible rows](#visible-rows)) are
  kept but left out of listings, counts, durations and exports, and adding a
  hidden track fails as for an unknown one. Positions in edits count only the
  visible entries. A hidden entry stays after the visible entry that came before
  it, and moves with it. Removing that entry leaves the hidden ones after the
  visible entry before it, and replacing a playlist's tracks keeps the hidden
  entries after the new list.
