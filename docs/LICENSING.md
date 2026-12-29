# Licensing and the clean-room policy

The project is licensed under **MIT**. To keep that license meaningful, we
follow the rules below.

## 1. No GPL code

Many existing music servers and players, including most Squeezebox-protocol and
Subsonic-compatible implementations, are licensed under the GPL or AGPL. Code
derived from any of them would make this project a derivative work under that
license. Check the license of any project before reading its source.

**Allowed:**

- Using other programs as a user to see what a music server can do. Features,
  workflows and general ideas aren't protected by copyright. Their code, text
  and artwork are.
- Reading **public protocol specifications and documentation**: UPnP Forum
  specs, the community Slimproto protocol wiki pages, the OpenSubsonic spec, and
  RFCs.
- Observing network traffic between your own devices (for example, a Wireshark
  capture between a Squeezebox-protocol server and a WiiM) to understand the
  wire protocol.

**Not allowed:**

- Copying, translating (Perl or C to Go) or closely paraphrasing source code,
  comments or non-trivial data tables from GPL projects.
- Reading a GPL implementation _while_ writing the equivalent component here. If
  you have studied such code in depth, say so in the PR, and have someone else
  write or review that component.
- Copying artwork, icons, CSS or skins from GPL or unlicensed projects.

PRs that touch protocol implementations include a short "Sources consulted" note
listing the specs and documents used.

## 2. Dependency license allowlist

**Allowed:** MIT, BSD-2-Clause, BSD-3-Clause, Apache-2.0, ISC, MPL-2.0
(file-level copyleft; OK when the files are unmodified), 0BSD for web packages,
and Unlicense for the desktop app only, for brassy/player's FLAC decoder. The
enforced lists are `allowed=` in [`scripts/notices.sh`](../scripts/notices.sh)
for the Go modules, `allowed` in
[`scripts/notices-web.mjs`](../scripts/notices-web.mjs) for the npm packages
bundled into the web UI, and `DESKTOP_EXTRA_LICENSES` in the `Makefile` for the
desktop app's additions; change them and this list together.

**Needs review:** LGPL. It is acceptable only for dynamically loaded or
WASM-embedded libraries, with a documented rationale.

**Not allowed:** GPL, AGPL, SSPL, or any dependency without a license.

`make check` runs `make notices-check`, which checks the licences of the Go
modules (with `go-licenses`) and of the npm packages the web UI bundle includes
(read from its source maps), and fails when
[THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md) is stale; `make notices`
rewrites it. `make desktop-check` does the same for the Go modules Brassy.app
links, with [desktop/THIRD_PARTY_NOTICES.md](../desktop/THIRD_PARTY_NOTICES.md),
which `make desktop-app` copies into the app. Build tools that ship nothing,
such as `lightningcss` (MPL-2.0), are not checked; they are used unmodified.

`rsvg-convert` (librsvg, LGPL) is used unmodified by `make desktop-icon` only,
to redraw the desktop app's icon. It is a developer tool, not a dependency: only
its output, the icon images, is committed, and none of its code ships. The icon
artwork (`desktop/build/icon.svg`) is this repository's own, under its MIT
license.

## 3. Dependencies in use

Direct dependencies, as in `go.mod` and `web/package.json`. Re-verify the
license when adding one.

| Dependency                                                            | Purpose                                     | License              |
| --------------------------------------------------------------------- | ------------------------------------------- | -------------------- |
| `modernc.org/sqlite`                                                  | SQLite, pure Go                             | BSD-3-Clause         |
| `github.com/pressly/goose/v3`                                         | Migrations                                  | MIT                  |
| `github.com/fsnotify/fsnotify`                                        | File watching                               | BSD-3-Clause         |
| `github.com/coder/websocket`                                          | WebSocket                                   | ISC                  |
| `github.com/knadh/koanf/v2` (with its yaml, file and confmap modules) | Config                                      | MIT                  |
| `github.com/rs/zerolog`                                               | Structured logging                          | MIT                  |
| `github.com/mattn/go-isatty`                                          | Coloured log output only on a terminal      | MIT                  |
| `golang.org/x/image`                                                  | Artwork resizing (`draw`) and WebP decoding | BSD-3-Clause         |
| `golang.org/x/text`                                                   | Unicode normalization                       | BSD-3-Clause         |
| `golang.org/x/crypto/argon2`                                          | Password hashing                            | BSD-3-Clause         |
| `golang.org/x/term`                                                   | Hidden password prompt in the CLI           | BSD-3-Clause         |
| `golang.org/x/time/rate`                                              | Login rate limits                           | BSD-3-Clause         |
| `github.com/hashicorp/golang-lru/v2`                                  | Bounded memory for the login rate limits    | MPL-2.0 (unmodified) |
| Vue, Vite, Pinia, Vue Router, Tailwind CSS                            | Frontend                                    | MIT                  |
| `@tanstack/vue-query`, `@tanstack/vue-virtual`                        | Frontend                                    | MIT                  |
| `@lucide/vue`                                                         | Icons                                       | ISC                  |

The desktop app (`desktop/go.mod`, checked by `make desktop-check`) adds these,
with their own dependencies:

| Dependency                                                                                                  | Purpose                                                       | License      |
| ----------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------- | ------------ |
| `github.com/wailsapp/wails/v3`                                                                              | Native window and menus                                       | MIT          |
| `github.com/brassy/player`                                                                                  | Slimproto player and audio output                             | MIT          |
| `github.com/hajimehoshi/go-mp3` (through brassy/player)                                                     | MP3 decoding                                                  | Apache-2.0   |
| `github.com/jfreymuth/oggvorbis` (through brassy/player)                                                    | Ogg Vorbis decoding                                           | MIT          |
| `github.com/mewkiz/flac`, `github.com/mewkiz/pkg/errutil`, `github.com/mewpkg/term` (through brassy/player) | FLAC decoding                                                 | Unlicense    |
| `golang.org/x/oauth2`                                                                                       | Spotify sign-in (PKCE, device code) and token refresh         | BSD-3-Clause |
| `github.com/hashicorp/mdns`                                                                                 | Finding Spotify Connect receivers on the LAN, for their names | MIT          |
| `github.com/miekg/dns` (through `hashicorp/mdns`)                                                           | DNS messages for mDNS                                         | BSD-3-Clause |
| `golang.org/x/net` (through `hashicorp/mdns`)                                                               | IPv4 and IPv6 multicast sockets for mDNS                      | BSD-3-Clause |

Tags, UPnP (SOAP, SSDP, GENA) and the Slimproto codec are our own code, written
from the specifications under the rules in section 1.

## 4. Bundled data

| Data                                                                              | Source                                                                                                    | License                       |
| --------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------- | ----------------------------- |
| `internal/auth/common_passwords.txt` (hashes of common passwords, to refuse them) | [SecLists](https://github.com/danielmiessler/SecLists) `Passwords/Common-Credentials/10k-most-common.txt` | MIT (notice kept in the file) |

## 5. ffmpeg

ffmpeg is LGPL or GPL depending on the build. We **never link or bundle it**. We
call a user-installed `ffmpeg` binary as a separate process over pipes, which is
ordinary "mere aggregation". The Docker image may include the distribution's
ffmpeg package as a separate program. The Containerfiles note that ffmpeg keeps
its own license; it is installed from the Alpine package, which carries its
license terms.

## 6. Spotify Soloist

Spotify Soloist is Spotify's closed-source Spotify Connect receiver, under
Spotify's own terms. We **never bundle, download or redistribute it**. The
desktop app runs a binary the user installs, as a separate process, or connects
to one the user runs, and talks to it over its WebSocket API.

## 7. Trademarks

"WiiM", "LinkPlay", "Squeezebox", "Subsonic", "Spotify", "DLNA" and "UPnP" are
trademarks of their respective owners. We use them only descriptively, to say
what we are compatible with. We don't use them in the project name or logo.

The Spotify logo and icon (`web/src/components/spotify/SpotifyLogo.vue`) are
Spotify's own files, unaltered in shape, from its
[design guidelines](https://developer.spotify.com/documentation/design), which
ask for them beside Spotify content. They are not covered by this project's MIT
license, and appear only with that content.

## 8. Spotify's private API

Brassy is an independent, unofficial project, with no affiliation to Spotify AB
and no endorsement or sponsorship from it. Using Spotify through Brassy remains
subject to Spotify's own terms. Trademarks are covered in
[section 7](#7-trademarks).

The desktop app's "Spotify's own mixes (experimental)" switch uses an
undocumented API that Spotify keeps for its own apps, and signs in with the
client ID of Spotify's desktop app. It is off by default, needs a separate
sign-in, and reads only what pages show (mixes, playlist tracks, artist pages),
never audio. It can stop working at any time, and Spotify may restrict an
account that uses it. The rest of the Spotify integration works without it.
