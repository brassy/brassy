# REST + WebSocket API (`/api/v1`)

This is the API used by the bundled web UI. It is JSON over HTTP, and real-time
updates arrive over a WebSocket. OpenSubsonic (`/rest/*`) and UPnP are separate
and are documented in [PROTOCOLS.md](PROTOCOLS.md).

## Conventions

- Lists use cursor pagination: `?limit=100&cursor=<opaque>`, and the response is
  `{ "items": [...], "next": "<cursor|null>", "total": 1234 }`.
- Sorting uses `?sort=title|artist|year|added|random&order=asc|desc`.
- Errors look like
  `{ "error": { "code": "not_found", "message": "album 12 not found" } }`, with
  a matching HTTP status.
- IDs are integers for library entities and strings for devices (UDN or MAC
  based).
- Auth is optional (`auth.enabled`). When it is on, requests carry a session
  cookie (`POST /api/v1/auth/login`) or `Authorization: Bearer <token>`, unsafe
  requests with the cookie must be same-origin, and `POST /scan`,
  `PUT /settings`, `PATCH /roots/{id}` and `GET /system` need the admin role.
  See [AUTH.md](AUTH.md).

## Library

| Method     | Path                                                                 | Notes                                                                                                                                                                       |
| ---------- | -------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| GET        | `/library/stats`                                                     | Counts, total duration, last scan                                                                                                                                           |
| POST       | `/library/match`                                                     | Body `{ items: [{ artist, album? }] }`, at most 50; answers `{ results }` in order, each `{ artistId?, albumId?, exact? }`, empty for no match                              |
| GET        | `/albums`                                                            | Filters: `artistId`, `genreId`, `year`, `decade`, `format=lossless\|hires`, `q`                                                                                             |
| GET        | `/albums/{id}`                                                       | Album with discs → tracks, artists and artwork ID, plus `folders` (`{ rootId, rootName, dir, path }`, disc subfolders counted as their parent), `sizeBytes` and `fileCount` |
| GET        | `/artists`                                                           | `role=albumartist\|artist\|composer\|conductor`                                                                                                                             |
| GET        | `/artists/{id}`                                                      | Artist with albums (grouped: albums, compilations, appears on)                                                                                                              |
| GET        | `/genres`                                                            | Genres with album and track counts                                                                                                                                          |
| GET        | `/genres/{id}`                                                       | One genre with its album and track counts                                                                                                                                   |
| GET        | `/tracks/{id}`                                                       | Full technical metadata, plus the absolute `path` and `fileModifiedAt`, which lists of tracks leave out                                                                     |
| GET        | `/folders?path=<rootId>/<rel>`                                       | Folder browse (dirs and tracks). An empty path lists the library roots                                                                                                      |
| GET        | `/search?q=&types=album,artist,track&limit=`                         | FTS5 with prefix matching                                                                                                                                                   |
| GET        | `/recent/added`, `/recent/played`, `/random/albums`                  | Home screen shelves                                                                                                                                                         |
| GET        | `/most-played/albums`, `/most-played/tracks`                         | `?limit=`. Albums rank by the summed plays of their tracks; never-played items are left out                                                                                 |
| GET        | `/history?limit=&cursor=`                                            | Plays, newest first: `{ id, playedAt, deviceId?, device?, track }`. `device` is the player's name when it is known; Subsonic scrobbles have `deviceId` `subsonic:<client>`  |
| GET        | `/starred`                                                           | Starred `{ artists, albums, tracks }`, most recently starred first                                                                                                          |
| PUT/DELETE | `/tracks/{id}/star`, `/albums/{id}/star`, `/artists/{id}/star`       | `204`. Starring again keeps the original time                                                                                                                               |
| PUT        | `/tracks/{id}/rating`, `/albums/{id}/rating`, `/artists/{id}/rating` | `{ rating: 0-5 }`, `204`. `0` removes the rating                                                                                                                            |

Tracks, albums and artists carry `starredAt` (Unix seconds) when starred. Tracks
and albums carry `rating` when rated, and tracks carry `playCount` once played.
Plays on every player and Subsonic scrobbles share one history, and stars and
ratings are shared with the Subsonic API.

## Artwork and streams (outside `/api/v1`, no auth, LAN-guarded)

| Method   | Path                          | Notes                                                                                                                                                                                                                                                                                                                                                                                                |
| -------- | ----------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| GET      | `/art/{artworkId}?size=N&v=V` | JPEG/PNG, with an `ETag`. Sizes 64, 128, 300, 600 and 1200; others snap to the next one up, and `0` is the original                                                                                                                                                                                                                                                                                  |
| GET/HEAD | `/stream/{trackId}?s=<token>` | Range requests, DLNA headers. `fmt=raw` is the default and the only format; transcoding (`flac`, `mp3`) comes in M5 and answers `501` until then. `head=<n>&from=<offset>` sends the file's first `n` bytes followed by those from `offset` on, as one body (Ogg Vorbis seeking for Slimproto players). `mp4sample=<n>` sends an M4A file whose head is rebuilt to start at sample `n` (M4A seeking) |

## Devices

| Method | Path                | Notes                                                                                                                                           |
| ------ | ------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------- |
| GET    | `/devices`          | All known players: online state, driver, model, capabilities                                                                                    |
| GET    | `/devices/{id}`     |                                                                                                                                                 |
| PATCH  | `/devices/{id}`     | `{ name, profile, preferredDriver, maxVolume }`. For a player with a twin, the name and `preferredDriver` (`upnp` or `slimproto`) apply to both |
| POST   | `/devices/discover` | Trigger an SSDP M-SEARCH now; answers `202`                                                                                                     |

## Sessions (playback per device)

`{deviceId}` can be `browser:<clientId>` for in-browser playback.
`GET /sessions` lists every session.

| Method | Path                                                           | Body / notes                                                                                                                               |
| ------ | -------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------ |
| GET    | `/sessions/{deviceId}`                                         | `{ state, index, positionMs, durationMs, volume, muted, shuffle, repeat, track }`                                                          |
| GET    | `/sessions/{deviceId}/queue`                                   | Paginated queue items                                                                                                                      |
| POST   | `/sessions/{deviceId}/queue`                                   | `{ trackIds?, albumId?, artistId?, folder?, mode: "replace"\|"append"\|"next", play: bool, startIndex? }` (`playlistId` queues a playlist) |
| PATCH  | `/sessions/{deviceId}/queue`                                   | `{ move: {from, to} }` or `{ remove: [positions] }`                                                                                        |
| DELETE | `/sessions/{deviceId}/queue`                                   | Clear                                                                                                                                      |
| POST   | `/sessions/{deviceId}/play`                                    | `{ index? }`                                                                                                                               |
| POST   | `/sessions/{deviceId}/pause` · `/stop` · `/next` · `/previous` |                                                                                                                                            |
| POST   | `/sessions/{deviceId}/seek`                                    | `{ positionMs }`                                                                                                                           |
| PUT    | `/sessions/{deviceId}/volume`                                  | `{ volume: 0-100 }` or `{ muted: bool }`                                                                                                   |
| PUT    | `/sessions/{deviceId}/mode`                                    | `{ shuffle: bool, repeat: "off"\|"one"\|"all" }`                                                                                           |
| POST   | `/sessions/{deviceId}/transfer`                                | `{ toDeviceId }`: move the queue and position to another player, stop the source and start playing on the target if it is online           |

## Playlists

| Method | Path                          | Body / notes                                                                                                                     |
| ------ | ----------------------------- | -------------------------------------------------------------------------------------------------------------------------------- |
| GET    | `/playlists`                  | `{ items: PlaylistSummary[] }`, by name                                                                                          |
| POST   | `/playlists`                  | `{ name, comment?, <source>? }` → `201` with the playlist                                                                        |
| GET    | `/playlists/{id}`             | The playlist with its tracks in order (a track can appear more than once)                                                        |
| PATCH  | `/playlists/{id}`             | `{ name?, comment? }`                                                                                                            |
| DELETE | `/playlists/{id}`             | `204`                                                                                                                            |
| POST   | `/playlists/{id}/items`       | `{ <source>, position? }`: insert before `position`, or append                                                                   |
| PATCH  | `/playlists/{id}/items`       | `{ move: {from, to} }` or `{ remove: [positions] }`                                                                              |
| GET    | `/playlists/{id}/export.m3u8` | Extended M3U with absolute file paths, as a download. Tracks stored in zip archives are left out, with a comment saying how many |

`<source>` is one of `trackIds`, `albumId`, `artistId`, `playlistId` or
`folder`, as for the queue. Changes return the updated playlist. Unknown tracks
or positions and an empty name are `400`. Playlists imported from m3u files in
the music folders (`readOnly: true`) cannot be changed or deleted through the
API (`403`, code `read_only`). A playlist holds at most 10,000 tracks. Play one
with `POST /sessions/{deviceId}/queue` `{ playlistId }`.

## UPnP callbacks (outside `/api/v1`)

| Method | Path                                | Notes                                                                         |
| ------ | ----------------------------------- | ----------------------------------------------------------------------------- |
| NOTIFY | `/upnp/event/{deviceUDN}/{service}` | GENA events from renderers (`service` is `AVTransport` or `RenderingControl`) |

## Admin

| Method  | Path          | Notes                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| ------- | ------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| POST    | `/scan`       | `{ full: bool }`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| GET     | `/scan`       | Progress: `{ running, scanned, total, errors[] }`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| GET/PUT | `/settings`   | Runtime-editable config: music dirs (each `{ id, path, name, enabled, available }`; `available` is false while the folder is missing, or empty although the library has tracks or imported playlists from it; they are kept) ReplayGain (`mode`, `preamp`, `preventClipping`) and ListenBrainz (`{ enabled, user?, error? }`; the token is never returned). PUT `{ "listenBrainz": { "token": "…" } }` checks the token with ListenBrainz before anything else in the request changes (400 if refused, 502 if ListenBrainz can't be reached) and stores it last, so a refused request stores no token; an empty token stops submitting and forgets where it got to. Toggles for UPnP, Slimproto and Subsonic are read-only |
| PATCH   | `/roots/{id}` | `{ enabled: bool }` switches a music folder on or off and returns it, as in `/settings`. A switched-off folder's tracks, and albums and artists left with none, are hidden from every client but kept; switching it on rescans. Sends `library.changed`                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| GET     | `/system`     | Version, uptime, ffmpeg found or not, advertise address                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |

## Accounts (with `auth.enabled`)

| Method            | Path                                            | Notes                                                    |
| ----------------- | ----------------------------------------------- | -------------------------------------------------------- |
| GET               | `/auth/status`                                  | `{ enabled, setup, user? }`; open to anyone              |
| POST              | `/auth/setup`, `/auth/login`, `/auth/logout`    | Open to anyone; setup needs the code from the server log |
| GET               | `/me`                                           | The logged-in user                                       |
| PUT               | `/me/password`                                  | Change your own password                                 |
| GET, DELETE       | `/me/sessions`, `/me/sessions/{id}`             | Web UI sessions                                          |
| GET, POST, DELETE | `/me/tokens`, `/me/app-passwords` (and `/{id}`) | The secret is in the `POST` response only                |
| GET, POST         | `/users`                                        | Admins only                                              |
| PUT, DELETE       | `/users/{id}`                                   | Admins only                                              |

Details, error codes and limits are in [AUTH.md](AUTH.md#api).

## WebSocket: `GET /api/v1/events`

The server sends JSON frames of the form
`{ "type": "...", "data": {...}, "ts": 1696760000 }`. Query parameters:
`client=<id>` (a stable id kept in `localStorage`), `player=1` (this tab plays
audio as the `browser:<id>` player) and `name=<text>` (its display name). The
newest connection for a client id owns its player. With logins on, the upgrade
needs the session cookie or a token, like any other request, and is refused with
`401` otherwise. When that session or token is revoked or expires, the server
closes the stream with status `1008` (policy violation).

The client can send `{ "type": "subscribe", "devices": ["uuid:...", "*"] }` and
`{ "type": "ping" }`.

| Type                                                  | Data                                                                                                     |
| ----------------------------------------------------- | -------------------------------------------------------------------------------------------------------- |
| `hello`                                               | Server version and a snapshot of devices and sessions                                                    |
| `device.online` / `device.offline` / `device.updated` | Device                                                                                                   |
| `player.state`                                        | Session state (state, index, position, volume, track). Sent on change, and once per second while playing |
| `queue.changed`                                       | `{ deviceId, version }`. The client refetches the queue                                                  |
| `scan.progress`                                       | `{ running, scanned, total, current }`                                                                   |
| `library.changed`                                     | `{ updateId }`. The client invalidates its caches                                                        |
| `annotations.changed`                                 | Stars or ratings changed, from the web UI or a Subsonic app. The client invalidates its caches           |
| `browser.command`                                     | Sent to a browser player: `{ cmd: "load"\|"play"\|"pause"\|"stop"\|"seek"\|"volume", ... }`              |

Browser-player clients report back with
`{ "type": "browser.status", "data": { state, url, positionMs, durationMs, volume, muted, ended?, error? } }`.
`ended: true` tells the session that the track finished on its own, so it
advances to the next one.

Sessions publish `positionAt` (Unix ms) with `positionMs`; clients interpolate
the position while playing.

The OpenAPI spec (`api/openapi.yaml`) generates the TypeScript types for the web
UI (`pnpm -C web gen:api`); CI fails if they differ.
