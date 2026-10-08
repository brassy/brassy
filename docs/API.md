# REST + WebSocket API (`/api/v1`)

This is the API used by the bundled web UI. It is JSON over HTTP, and real-time updates arrive over a WebSocket.
OpenSubsonic (`/rest/*`) and UPnP are separate and are documented in [PROTOCOLS.md](PROTOCOLS.md).

## Conventions

- Lists use cursor pagination: `?limit=100&cursor=<opaque>`, and the response is
  `{ "items": [...], "next": "<cursor|null>", "total": 1234 }`.
- Sorting uses `?sort=title|artist|year|added|random&order=asc|desc`.
- Errors look like `{ "error": { "code": "not_found", "message": "album 12 not found" } }`, with a matching HTTP status.
- IDs are integers for library entities and strings for devices (UDN or MAC based).
- Auth is optional. When it is on, requests carry a session cookie (`POST /api/v1/auth/login`) or `Authorization: Bearer <token>`.

## Library

| Method | Path | Notes |
|---|---|---|
| GET | `/library/stats` | Counts, total duration, last scan |
| GET | `/albums` | Filters: `artistId`, `genreId`, `year`, `decade`, `format=lossless\|hires`, `q` |
| GET | `/albums/{id}` | Album with discs → tracks, artists and artwork ID |
| GET | `/artists` | `role=albumartist\|artist\|composer` |
| GET | `/artists/{id}` | Artist with albums (grouped: albums, compilations, appears on) |
| GET | `/genres` | Genres with album and track counts |
| GET | `/tracks/{id}` | Full technical metadata |
| GET | `/folders?path=<rel>` | Folder browse (dirs and tracks) |
| GET | `/search?q=&types=album,artist,track&limit=` | FTS5 with prefix matching |
| GET | `/recent/added`, `/recent/played`, `/random/albums` | Home screen shelves |

## Artwork and streams (outside `/api/v1`, no auth, LAN-guarded)

| Method | Path | Notes |
|---|---|---|
| GET | `/art/{artworkId}?size=64\|300\|600\|0` | JPEG/PNG, with an `ETag` |
| GET/HEAD | `/stream/{trackId}?s=<token>&fmt=raw\|flac\|mp3` | Range requests, DLNA headers |

## Devices

| Method | Path | Notes |
|---|---|---|
| GET | `/devices` | All known players: online state, driver, model, capabilities |
| GET | `/devices/{id}` | |
| PATCH | `/devices/{id}` | `{ name, profile, preferredDriver, maxVolume }` |
| POST | `/devices/discover` | Trigger an SSDP M-SEARCH now |

## Sessions (playback per device)

`{deviceId}` can be `browser:<clientId>` for in-browser playback.

| Method | Path | Body / notes |
|---|---|---|
| GET | `/sessions/{deviceId}` | `{ state, index, positionMs, durationMs, volume, muted, shuffle, repeat, track }` |
| GET | `/sessions/{deviceId}/queue` | Paginated queue items |
| POST | `/sessions/{deviceId}/queue` | `{ trackIds?, albumId?, playlistId?, artistId?, mode: "replace"\|"append"\|"next", play: bool, startIndex? }` |
| PATCH | `/sessions/{deviceId}/queue` | `{ move: {from, to} }` or `{ remove: [positions] }` |
| DELETE | `/sessions/{deviceId}/queue` | Clear |
| POST | `/sessions/{deviceId}/play` | `{ index? }` |
| POST | `/sessions/{deviceId}/pause` · `/stop` · `/next` · `/previous` | |
| POST | `/sessions/{deviceId}/seek` | `{ positionMs }` |
| PUT | `/sessions/{deviceId}/volume` | `{ volume: 0-100 }` or `{ muted: bool }` |
| PUT | `/sessions/{deviceId}/mode` | `{ shuffle: bool, repeat: "off"\|"one"\|"all" }` |
| POST | `/sessions/{deviceId}/transfer` | `{ toDeviceId }`: move the queue and position to another player |

## Playlists

`GET/POST /playlists`, `GET/PATCH/DELETE /playlists/{id}`,
`POST /playlists/{id}/items` `{ trackIds, position? }`, and `GET /playlists/{id}/export.m3u8`.

## Admin

| Method | Path | Notes |
|---|---|---|
| POST | `/scan` | `{ full: bool }` |
| GET | `/scan` | Progress: `{ running, scanned, total, errors[] }` |
| GET/PUT | `/settings` | Runtime-editable config: music dirs, toggles for UPnP, Slimproto and Subsonic |
| GET | `/system` | Version, uptime, ffmpeg found or not, advertise address |
| GET/POST/DELETE | `/users`, `/tokens` | When auth is enabled |

## WebSocket: `GET /api/v1/events`

The server sends JSON frames of the form `{ "type": "...", "data": {...}, "ts": 1696760000 }`.
The client can send `{ "type": "subscribe", "devices": ["uuid:...", "*"] }`.

| Type | Data |
|---|---|
| `hello` | Server version and a snapshot of devices and sessions |
| `device.online` / `device.offline` / `device.updated` | Device |
| `player.state` | Session state (state, index, position, volume, track). Sent on change, and once per second while playing |
| `queue.changed` | `{ deviceId, version }`. The client refetches the queue |
| `scan.progress` | `{ scanned, total, current }` |
| `library.changed` | `{ updateId }`. The client invalidates its caches |
| `browser.command` | Sent to a browser player: `{ cmd: "load"\|"play"\|"pause"\|"seek"\|"volume", ... }` |

Browser-player clients report back with `{ "type": "browser.status", "data": { state, positionMs, ... } }`.

The OpenAPI spec (`api/openapi.yaml`) is written in M1 and used to generate the TypeScript client for the web UI.
