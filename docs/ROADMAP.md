# Roadmap

Each milestone ends in a working, releasable state with a `CHANGELOG.md` entry
and a tag: `v0.1.0` after M3, then a minor bump for each later milestone.

## Status

| Milestone | State                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| --------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| M0        | Implemented                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| M1        | Implemented. A 10k-track synthetic library scans in about 4 s; an unchanged rescan takes well under 1 s                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| M2        | Implemented and tested in a headless browser (play, seek, auto-advance, queue restored after restart)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| M3        | Implemented and tested against a simulated renderer. On a WiiM Pro Plus: discovery, play, pause, seek, next, previous, volume, gapless playback, moving playback between players, detaching when Spotify takes over, and track info and art in the WiiM Home app work. **All acceptance criteria pass on a WiiM Pro Plus** (released as `v0.1.0`)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| M4        | Implemented and tested with unit tests and against a real library. The WiiM Home app (iOS), VLC on iOS and VLC on macOS find the server, browse it, show album art and play from it; through the WiiM Home app, the WiiM Pro Plus streams straight from Brassy. None of these clients used `Search` or eventing, which are covered by tests only. BubbleUPnP (Android) and Device Spy (Windows) are not tested yet                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| M5        | Not built; deferred. Transcoding and device profiles are described below                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| M6        | Driver implemented (on by default, `--no-slimproto` turns it off) and tested with unit tests and a fake player. On a WiiM Pro Plus in Squeezelite mode: play, gapless switches (including short tracks, and seamless by ear), pause, resume, stop, frame-accurate FLAC seeking and `audg` gain work, and after a Brassy restart, the track starts again at the position where the sound stopped (verified on the WiiM, about 5 s after it reconnects): the WiiM goes silent as soon as its stream is cut, so it cannot play on from its buffer. The WiiM Home app shows track info and art, and its buttons, volume and power control Brassy. The UPnP and Slimproto twins of a WiiM show as one device with a protocol switch. On a Mac, a Go Squeezebox-protocol menu bar client connects and plays; squeezelite itself on a laptop is not tested yet (to verify). ReplayGain, sent in `strm s`, works on the WiiM: identical tracks tagged 12 dB apart play at different levels across gapless switches. Multi-room sync is still to do |
| M7        | Implemented and tested with unit tests and, using curl, against a synthetic library. On iOS, Substreamer logs in over plain `http://`, browses, searches, plays and seeks, shows cover art, manages playlists, stars and rates, and downloads for offline use. Symfonium, Feishin and casting to the WiiM from an app are not tested yet (to verify)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| M8        | Partly implemented: playlists, play history, ReplayGain, several music folders, logins, packaging and ListenBrainz work; the Homebrew formula waits for a public repository, and optional Last.fm scrobbling and lyrics are not built                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |

## M0: Project skeleton

**Deliverables**

- `go.mod` and `cmd/brassyd/main.go` with flags and config loading (koanf) and
  zerolog structured logging
- An HTTP server with `/healthz` and graceful shutdown
- A `web/` Vite + Vue 3 + Tailwind v4 scaffold, embedded via `go:embed`, with an
  SPA fallback
- A Makefile (`dev`, `build`, `test`, `lint`, `check`, `web`,
  `release-snapshot`)
- CI (GitHub Actions) running `go vet`, `golangci-lint`, `go test -race`, the
  web build and tests, `go-licenses`, `commitlint` on the PR title and commits,
  and a changelog guard
- goreleaser config for darwin/linux on amd64/arm64, plus a Docker image
- `CHANGELOG.md` in Keep a Changelog format and `CONTRIBUTING.md` with
  Conventional Commits

**Acceptance:** `make build && ./bin/brassyd` serves the placeholder UI at
`:8080`, and CI is green.

## M1: Scanner, library and REST, with a library-only UI

**Deliverables**

- The SQLite store, migrations and the schema from
  [DATA_MODEL.md](DATA_MODEL.md)
- The scanner: walk, tag and tech parsing for FLAC, MP3, M4A, WAV, AIFF and OGG,
  incremental rescans, fsnotify watching
- The artwork service, with embedded and folder art, resizing and a disk cache
- The library service and REST endpoints for albums, artists, genres, folders,
  search and stats, plus `openapi.yaml`
- Web UI: Home, Albums grid, Album detail, Artists, Search, Folders, Settings
  (folders and rescan)

**Acceptance**

- Scanning a 10k-track test library works. Rescanning an unchanged library takes
  under 5 s.
- Adding a file to a watched folder makes it appear in the UI within 5 s.
- Golden-file unit tests cover the tag parsers, using small fixture files that
  are generated (with ffmpeg in the test setup) rather than committed
  copyrighted audio.

## M2: Streaming and browser playback

**Deliverables**

- `/stream/{id}` with Range and HEAD support, correct MIME types and DLNA
  headers
- The playback service, with sessions, the queue, shuffle and repeat,
  persistence and the actor model
- The `browser` virtual player and the WebSocket event stream
- UI: now-playing bar, Queue view, Now Playing view, keyboard shortcuts

**Acceptance:** you can play an album in the browser with seeking. The queue
survives a server restart.

## M3: UPnP control point that drives a WiiM (first end-to-end milestone, `v0.1.0`)

**Deliverables**

- SSDP discovery, device descriptions and the device registry, with a Devices
  view
- AVTransport and RenderingControl SOAP calls, GENA subscriptions and polling as
  a fallback
- The gapless state machine using `SetNextAVTransportURI`
- DIDL-Lite metadata with album art
- The `advertise_address` auto-detection
- The LinkPlay helper for device info and volume
- A WiiM capability matrix recorded in PROTOCOLS.md from real tests

**Acceptance** (on a WiiM Pro Plus, the device Brassy is tested on)

- The WiiM appears in the device picker within 5 s of start-up.
- An album plays on the WiiM, and play, pause, seek, next, previous and volume
  all work from the web UI.
- A gapless test album (a live album or a classical work) has no audible gap.
- Starting Spotify on the WiiM detaches the session cleanly, with no fight over
  control.
- The WiiM Home app's "now playing" shows correct metadata and art.

## M4: UPnP MediaServer

**Deliverables:** the MediaServer device description, ContentDirectory `Browse`
and `Search`, ConnectionManager, SSDP advertising and the browse tree from
PROTOCOLS.md.

**Acceptance:** the library can be browsed and played from the WiiM Home app
(its media server browser), from BubbleUPnP and from VLC. The server passes
basic checks with Device Spy (or `gupnp-av-cp`).

## M5: Transcoding and device profiles

**Deliverables:** ffmpeg detection, the transcode pipeline (to FLAC, or
optionally MP3 for weak devices), YAML device profiles, the per-track decision
logic, a "transcoded" badge in the UI, and support for DSF, DFF, APE and WavPack
in the scanner.

**Acceptance:** DSD and 384 kHz files play on the WiiM after automatic
conversion to FLAC at a supported rate. Native formats are still streamed
bit-perfect, which is verified by comparing a hash of the bytes served with a
hash of the source file.

## M6: Slimproto driver

**Deliverables:** a UDP discovery responder, the TCP 3483 server, the HELO, STAT
and strm codec, volume, gapless playback via STMd, and driver selection per
device.

**Acceptance:** the WiiM (if its firmware has the Squeezebox-protocol client)
and Squeezelite on a laptop both connect and play with gapless transitions.
Multi-room sync is a stretch goal (M6.1).

## M7: OpenSubsonic API

**Deliverables:** the endpoint subset from PROTOCOLS.md, token, salt and API-key
auth, and JSON and XML output.

**Acceptance:** Symfonium, Substreamer and Feishin can log in, browse, search,
stream and show cover art. Symfonium can cast to the WiiM.

## M8: Polish and 1.0

- Playlists: m3u import, CRUD and export (implemented; browsing and playing them
  from the WiiM Home app and VLC works)
- Play history, stars and ratings, and a "most played" view (implemented)
- ReplayGain (implemented) on Squeezelite players and in the browser, not over
  UPnP ([design](ARCHITECTURE.md#replaygain-internalplaybackreplaygaingo))
- Multiple library roots with per-root enable and disable (implemented): a
  switched-off folder is hidden from every client but keeps its stars, history
  and playlist entries. Subsonic apps can browse one folder at a time with
  `musicFolderId`
- Auth (implemented): accounts with an admin role, web logins, API tokens and
  app passwords for Subsonic apps, off by default ([AUTH.md](AUTH.md))
- Packaging: a container image (host network) with a health check, a Compose
  file, a launchd plist for macOS and a systemd unit for Linux (implemented); a
  Homebrew formula in the `brassy/tap` tap (to do: the release downloads must be
  public first)
- Docs: a [user guide](USER_GUIDE.md) and [troubleshooting](TROUBLESHOOTING.md)
  (multicast, firewalls, macOS Local Network permission) (written)
- ListenBrainz scrobbling (implemented): every play, from players and Subsonic
  apps, is sent with a user token set on the Settings page, and plays made while
  offline are sent later. Tested against a fake ListenBrainz API only (to verify
  with a real account)
- Optional: Last.fm scrobbling and lyrics display

**Acceptance for 1.0:** stable for 2 weeks of daily use. Upgrades from 0.x keep
the DB through migrations. No known data-loss bugs.

Ideas beyond these milestones, and the ones not planned, are in
[BACKLOG.md](../BACKLOG.md).
