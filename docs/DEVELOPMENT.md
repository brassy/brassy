# Development

Setting up, building and testing Brassy. Design is in
[ARCHITECTURE.md](ARCHITECTURE.md); working rules are in
[AGENTS.md](../AGENTS.md).

## Prerequisites

- Go 1.27.5 or later, as in `go.mod`
- Node.js 26 LTS with pnpm (the version pinned in `web/package.json`)
- `golangci-lint` v2, for `make lint`, `make fmt` and `make check`
- `npx` (with Node.js), which runs Prettier for `make fmt` and `make fmt-check`
- Optional: `ffmpeg` (for `make fixtures`, and for the tests that skip without
  it)
- Optional: `goreleaser`, `git-cliff`
- For the desktop app (`desktop/`, macOS 13 or later): the Xcode Command Line
  Tools, for cgo

## Repository layout

```
brassy/
├── cmd/
│   ├── brassyd/             # main: flags, signal handling
│   ├── fakerenderer/        # simulated UPnP renderer for development
│   └── slimprobe/           # logs what Squeezebox-protocol players send (M6 research)
├── internal/
│   ├── app/                 # wiring: starts every component
│   ├── config/              # koanf loading, defaults, validation
│   ├── logging/             # zerolog setup
│   ├── auth/                # accounts, passwords, sessions, tokens, app passwords, login limits
│   ├── version/             # build version and commit
│   ├── zipfs/               # zip archives read as folders
│   ├── binread/             # reads the audio file parsers share
│   ├── flacseek/            # frame-accurate FLAC seeking
│   ├── pcmseek/             # sample-accurate WAV and AIFF seeking
│   ├── oggseek/             # page-accurate Ogg Vorbis seeking
│   ├── mp4seek/             # frame-accurate M4A seeking, by rebuilding the moov
│   ├── store/               # SQLite open, migrations/, queries
│   ├── scanner/             # walker, watcher, writer; meta/ holds the tag + tech parsers
│   ├── library/             # read-side queries used by all frontends
│   ├── artwork/             # extract, resize, cache
│   ├── stream/              # /stream handler, DLNA headers
│   ├── playback/            # sessions (actors), queue, device registry, Player interface
│   ├── listenbrainz/        # submits the play history to ListenBrainz
│   ├── player/
│   │   ├── upnp/            # SSDP discovery, SOAP, AVTransport/RenderingControl, GENA, DIDL-Lite
│   │   │   └── upnptest/    # fake MediaRenderer for tests
│   │   ├── slimproto/       # TCP 3483 server, codec
│   │   ├── linkplay/        # WiiM HTTP API helper
│   │   └── browser/         # virtual player bridged over WebSocket
│   ├── server/
│   │   ├── rest/            # /api/v1 handlers, WebSocket
│   │   ├── upnpcd/          # MediaServer: ContentDirectory, ConnectionManager, DIDL-Lite
│   │   ├── subsonic/        # OpenSubsonic /rest
│   │   └── spa/             # embedded web UI with index.html fallback
│   ├── events/              # pub/sub bus
│   └── netutil/             # advertise address detection, LAN guard
├── web/                     # Vue 3 + Vite + Tailwind app (see WEB_UI.md), embed.go
├── desktop/                 # macOS desktop app, its own Go module with cgo (see ARCHITECTURE.md)
│   └── internal/            # about: the About panel; config: saved settings, server
│                            # discovery; connect: the window's page;
│                            # connectname: names of Spotify Connect devices; links: opens links in
│                            # the browser; nowplaying: media keys and macOS Now Playing;
│                            # proxy: loopback UI proxy; secrets: the keychain; soloist: the Soloist
│                            # client; spotify: the Spotify account and its page's endpoints
├── api/openapi.yaml         # source of web/src/api/schema.d.ts: after editing, run pnpm -C web gen:api (CI checks)
├── deploy/                  # Containerfiles, compose.yaml, launchd plist, systemd unit, sample config.yaml
├── testdata/                # generated fixtures (gitignored) + fixture generator script
├── scripts/                 # notices, release notes, archive link rewriting
├── docs/                    # topic docs (index in docs/README.md), handoff template
├── backlogs/                # one file per idea too big for BACKLOG.md
├── Makefile
├── .goreleaser.yaml
├── .template.json           # the claude-repo-template version and inputs this repo follows
├── AGENTS.md                # working rules; CLAUDE.md only imports it
├── CHANGELOG.md
├── CONTRIBUTING.md
├── THIRD_PARTY_NOTICES.md   # written by make notices; desktop/ has its own
└── LICENSE
```

Dependency direction is `cmd → server/* → playback, library → store`. Drivers
implement `playback.Player`. Nothing in `internal/library` or
`internal/playback` imports a protocol package.

## Make targets

| Target                          | Does                                                                                                                                                                                                  |
| ------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `make check`                    | `check-go` and `check-web`: with `make fmt-check`, the gate before every commit                                                                                                                       |
| `make check-go`                 | `vet`, `lint-go`, `test-go` and `notices-check`. CI runs the same through the shared `go.yml` workflow                                                                                                |
| `make check-web`                | `lint-web`, `test-web`, `api-check` and a web build. CI runs it as its own job                                                                                                                        |
| `make dev`                      | Runs `vp dev` (port 5173, with a proxy) and `go run ./cmd/brassyd`. Pass server flags with `ARGS="--music /path/to/music"`                                                                            |
| `make web`                      | `pnpm -C web build` (`vp build`), which produces `web/dist/app`                                                                                                                                       |
| `make build`                    | `make web`, then a `CGO_ENABLED=0` `go build -trimpath` of `./cmd/brassyd` into `bin/brassyd`, with the version in the ldflags, and a `brassyd` symlink to it                                         |
| `make install`                  | `make web`, then the same build into `$GOBIN`                                                                                                                                                         |
| `make run`                      | `make build`, then runs `bin/brassyd`, which serves the built UI on port 8080. Pass server flags with `ARGS="--music /path/to/music"`                                                                 |
| `make test`                     | `make test-go` (`go test -race ./...`; `make race` is the same) and `make test-web` (`pnpm -C web test`, `vp test`)                                                                                   |
| `make lint`                     | `make lint-go` (`golangci-lint run`, which also checks Go formatting) and `make lint-web` (`vp check`: Oxfmt and Oxlint, then `vue-tsc`)                                                              |
| `make vet`                      | `go vet ./...`                                                                                                                                                                                        |
| `make api-check`                | Regenerates `web/src/api/schema.d.ts` from `api/openapi.yaml` and fails if it changed                                                                                                                 |
| `make fmt`                      | Formats Go (`golangci-lint fmt`: gofumpt, goimports and golines, also in `desktop/`), `web/` (`vp fmt`), and Markdown, YAML and JSON elsewhere (Prettier, which wraps Markdown at 80 columns)         |
| `make fmt-check`                | Prettier only, changing nothing: fails when a file needs formatting. `make lint` checks Go and web formatting                                                                                         |
| `make audit`                    | govulncheck: known vulnerabilities the code can reach                                                                                                                                                 |
| `make notices`                  | Writes THIRD_PARTY_NOTICES.md from the Go modules the release binaries link and the npm packages in the web UI they embed, after checking their licences                                              |
| `make notices-check`            | Fails on a licence off the allowlist, or when THIRD_PARTY_NOTICES.md is stale                                                                                                                         |
| `make desktop`                  | `make web`, then builds the desktop app with cgo into `bin/Brassy`                                                                                                                                    |
| `make desktop-app`              | `make desktop`, then wraps it as `bin/Brassy.app` with its icon, `LICENSE` and `desktop/THIRD_PARTY_NOTICES.md`                                                                                       |
| `make desktop-zip`              | `make desktop-app` for Apple silicon, on any Mac, then signs a copy ad hoc and zips it as `bin/brassy_<version>_macos_arm64.zip` with its `.sha256` file, as releases carry them                      |
| `make desktop-icon`             | Redraws the app icon (`desktop/build/AppIcon.icns` and `appicon.png`) from `desktop/build/icon.svg`. Needs `rsvg-convert` (`brew install librsvg`); the outputs are committed, so other targets don't |
| `make desktop-check`            | `desktop-notices-check`, then `go vet`, `golangci-lint run`, `go test -race` and `desktop-audit` inside `desktop/`. Needs macOS                                                                       |
| `make desktop-audit`            | `make audit` for the desktop app's module. Needs macOS                                                                                                                                                |
| `make desktop-notices`          | Writes `desktop/THIRD_PARTY_NOTICES.md` from the Go modules Brassy.app links and the npm packages in its web UI, after checking their licences. Needs what `make desktop` does                        |
| `make desktop-notices-check`    | Fails on a licence off the allowlist, or when `desktop/THIRD_PARTY_NOTICES.md` is stale                                                                                                               |
| `make web-deps`                 | Installs the web dependencies                                                                                                                                                                         |
| `make clean`                    | Removes the build output                                                                                                                                                                              |
| `make fixtures`                 | Generates short sine-wave test albums with ffmpeg and tags them: 4 albums by default, one each in FLAC, MP3, M4A and WAV. For more, see [testdata/README.md](../testdata/README.md)                   |
| `make changelog-draft`          | `git cliff --unreleased`. Paste the edited output into CHANGELOG.md                                                                                                                                   |
| `make release-notes TAG=vX.Y.Z` | Prints a version's CHANGELOG section, as the release uses it                                                                                                                                          |
| `make release-check`            | `goreleaser check`                                                                                                                                                                                    |
| `make release-snapshot`         | `goreleaser release --snapshot --clean`                                                                                                                                                               |

## Sample config

[`deploy/config.example.yaml`](../deploy/config.example.yaml) lists every
setting with its default and a short comment. How environment variables are
named, and which source wins, is in the
[user guide](USER_GUIDE.md#configuration). The flags:

| Flag                                      | Sets                                                            |
| ----------------------------------------- | --------------------------------------------------------------- |
| `-config <path>`                          | the config file to read                                         |
| `-music <dir>`                            | `music_dirs` (repeatable)                                       |
| `-data <dir>`                             | `data_dir`                                                      |
| `-listen <addr>`                          | `http.listen`, e.g. `:8080`                                     |
| `-advertise <ip>`                         | `advertise_address`                                             |
| `-name <name>`                            | `server_name`                                                   |
| `-log-level <level>`, `-log-format <fmt>` | `log.level` (`trace` to `error`), `log.format` (`text`, `json`) |
| `-no-upnp`                                | turns off `upnp.enabled` and `upnp.mediaserver`                 |
| `-no-slimproto`                           | turns off `slimproto.enabled`                                   |
| `-no-watch`                               | turns off `scan.watch`                                          |
| `-healthcheck`                            | asks a running Brassy for `/healthz`, then exits 0 or 1         |
| `-version`                                | prints the version and exits                                    |

## Testing strategy

- **Unit tests:** tag and tech parsers (golden fixtures), album grouping,
  DIDL-Lite rendering (golden XML), the Slimproto codec (byte-level golden
  tests), the queue and session state machine (table-driven, with a fake
  `Player`), and Range handling.
- **Integration tests:** a fake UPnP renderer in Go
  (`internal/player/upnp/upnptest`). It is a small test server that implements
  AVTransport, RenderingControl, ConnectionManager and GENA, records the actions
  it receives, and simulates track end, gapless handoff, volume changes on the
  device and another app taking over. It runs in CI without real hardware.
- **Manual testing without a WiiM:**
  `go run ./cmd/fakerenderer -listen 127.0.0.1:49200` runs the same fake as a
  standalone renderer that advances tracks in real time. Point Brassy at it with
  `BRASSY_UPNP__RENDERERS=http://127.0.0.1:49200/desc.xml brassyd --advertise 127.0.0.1 --music /path/to/music`.
  `-name` sets the friendly name, `-no-gapless` stops it offering
  `SetNextAVTransportURI`, `-lag 700ms` delays the effect of commands, and
  `-wiim` mimics quirks seen on a WiiM Pro Plus (a placeholder track URI, the
  full duration as the position while stopped, `STOPPED` while seeking, and the
  previous track's position for a moment after switching tracks).
- **Slimproto players:** `go run ./cmd/slimprobe` answers discovery on UDP 3483,
  accepts players on TCP 3483 and logs their messages.
  `-play http://<server-ip>:8080/stream/<id>,…` plays tracks gaplessly on the
  first player that starts one (quiet, louder from 10 s to 20 s to show whether
  `audg` works, a 3 s pause at 25 s); it resends the first track every 15 s
  until the player starts it. `-http-log` also logs requests to the advertised
  HTTP port and answers JSON-RPC there with a synthetic playing track,
  `-cli 9090` answers the command line, and `-tcp-log 9000` logs raw data sent
  to other TCP ports. `-name`, `-http-port` and `-advertise` set what discovery
  replies announce, and `-prepare` sends `aude`, `strm q` and `strm f` before
  playing; `-h` lists every flag. Its logs contain the player's MAC address:
  don't commit them.
- **Hardware tests (manual, checklist per release):** run against a real WiiM
  (Brassy is tested on a WiiM Pro Plus).
  1. Discovery.
  2. Play, pause, seek, next.
  3. Gapless album.
  4. Hi-res 24/192 FLAC.
  5. Volume and mute sync both ways (change volume in the WiiM app and check
     that the UI updates).
  6. Detach when switching to Spotify.
  7. Browse from the WiiM Home app.
- **Tools:** BubbleUPnP (Android) as a reference control point, Device Spy (UPnP
  Developer Tools) or `gupnp-universal-cp`, Wireshark (with the `ssdp` and
  `http` filters), `curl -k https://<wiim-ip>/httpapi.asp?command=getStatusEx`,
  and `ffprobe` for checking streams.

## Running on a server

Release archives include the files below, and each one has install steps in its
header comment.

- **Linux:** `deploy/brassyd.service` is a systemd unit that runs brassyd as the
  system user `brassyd`, reads `/etc/brassyd/config.yaml` and keeps its data in
  `/var/lib/brassyd`. It needs no capabilities or root, because every port it
  uses ([ports](PROTOCOLS.md#ports-summary)) is above 1024.
- **macOS:** `deploy/io.github.brassy.brassyd.plist` is a launchd agent for
  `~/Library/LaunchAgents`. It runs as your user, so allow "Local Network"
  access when macOS asks.
- **Containers:** `deploy/compose.yaml` runs the `ghcr.io/brassy/brassyd` image
  with Docker Compose or Podman Compose; the `docker run` command is in the
  [user guide](USER_GUIDE.md#install). The image's `HEALTHCHECK` runs
  `brassyd -healthcheck`, which requests `/healthz` on the configured
  `http.listen` port. To build the image from source, run
  `docker build -f deploy/Containerfile -t brassyd .`;
  `deploy/Containerfile.release` is the variant goreleaser uses.

## CI

The workflows in `.github/workflows` only hold triggers, permissions and inputs;
their jobs come from the shared workflows in
[tallica/workflows](https://github.com/tallica/workflows), pinned at `@v1`.
`ci.yml` runs `go.yml` (build, vet and race tests with ffmpeg installed,
golangci-lint, `make fmt-check`, `make audit`, `make notices-check`) and
`check.yml` with `make check-web`. Its `desktop` job is `check.yml` on macOS,
running `make desktop` and `make desktop-check`. `release.yml` runs the `go.yml`
and `check.yml` checks on a `v*` tag, then `release-ghcr.yml`, which runs
GoReleaser and pushes the image, and `release-macos.yml`, which adds Brassy.app
to the draft release ([RELEASING.md](RELEASING.md)). `pr.yml` runs commitlint
and the CHANGELOG guard on pull requests, and `vuln.yml` runs `make audit` and
`make desktop-audit` weekly. What passing means stays here, in the Makefile and
the configs.
