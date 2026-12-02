# Licensing and the clean-room policy

The project is licensed under **MIT**. To keep that license meaningful, we follow the rules below.

## 1. No GPL code

Many existing music servers and players, including most Squeezebox-protocol and Subsonic-compatible
implementations, are licensed under the GPL or AGPL. Code derived from any of them would make this
project a derivative work under that license. Check the license of any project before reading its source.

**Allowed:**
- Using other programs as a user to see what a music server can do. Features, workflows and
  general ideas aren't protected by copyright. Their code, text and artwork are.
- Reading **public protocol specifications and documentation**: UPnP Forum specs, the community
  Slimproto protocol wiki pages, the OpenSubsonic spec, and RFCs.
- Observing network traffic between your own devices (for example, a Wireshark capture between a
  Squeezebox-protocol server and a WiiM) to understand the wire protocol.

**Not allowed:**
- Copying, translating (Perl or C to Go) or closely paraphrasing source code, comments or
  non-trivial data tables from GPL projects.
- Reading a GPL implementation *while* writing the equivalent component here. If you have studied
  such code in depth, say so in the PR, and have someone else write or review that component.
- Copying artwork, icons, CSS or skins from GPL or unlicensed projects.

PRs that touch protocol implementations include a short "Sources consulted" note listing the specs and documents used.

## 2. Dependency license allowlist

**Allowed:** MIT, BSD-2-Clause, BSD-3-Clause, Apache-2.0, ISC, Zlib, MPL-2.0 (file-level copyleft; OK
when the files are unmodified), Unlicense, CC0-1.0.

**Needs review:** LGPL. It is acceptable only for dynamically loaded or WASM-embedded libraries, with a documented rationale.

**Not allowed:** GPL, AGPL, SSPL, or any dependency without a license.

CI runs `go-licenses check ./... --allowed_licenses=MIT,BSD-2-Clause,BSD-3-Clause,Apache-2.0,ISC,MPL-2.0`
and `license-checker-rseidelsohn --onlyAllow "MIT;ISC;BSD-2-Clause;BSD-3-Clause;Apache-2.0;0BSD;MPL-2.0"`
for `web/` (both via `make licenses`). MPL-2.0 is allowed for build tools such as `lightningcss`, used unmodified.

## 3. Planned dependencies (to re-verify when adding)

| Dependency | Purpose | License |
|---|---|---|
| `modernc.org/sqlite` | SQLite, pure Go | BSD-3-Clause |
| `github.com/pressly/goose/v3` | Migrations | MIT |
| `github.com/go-chi/chi/v5` (optional) | Router | MIT |
| `github.com/dhowden/tag` | Tag reading | BSD-2-Clause |
| `github.com/huin/goupnp` | UPnP SOAP/SSDP client | BSD-2-Clause |
| `github.com/koron/go-ssdp` | SSDP advertise | MIT |
| `github.com/fsnotify/fsnotify` | File watching | BSD-3-Clause |
| `github.com/coder/websocket` | WebSocket | ISC |
| `github.com/knadh/koanf/v2` | Config | MIT |
| `github.com/rs/zerolog` | Structured logging | MIT |
| `github.com/disintegration/imaging` | Image resize | MIT |
| `golang.org/x/text` | Unicode normalization | BSD-3-Clause |
| `golang.org/x/crypto/argon2` | Password hashing | BSD-3-Clause |
| `golang.org/x/term` | Hidden password prompt in the CLI | BSD-3-Clause |
| `github.com/alexedwards/scs/v2` | Web UI sessions | MIT |
| `github.com/felixge/httpsnoop` | Wrapping response writers without hiding optional interfaces | MIT |
| `golang.org/x/time/rate` | Login rate limits | BSD-3-Clause |
| `github.com/hashicorp/golang-lru/v2` | Bounded memory for the login rate limits | MPL-2.0 (unmodified) |
| Vue, Vite, Pinia, Vue Router, Tailwind CSS | Frontend | MIT |
| `@tanstack/vue-query`, `@tanstack/vue-virtual` | Frontend | MIT |
| `lucide-vue-next` | Icons | ISC |

## 4. Bundled data

| Data | Source | License |
|---|---|---|
| `internal/auth/common_passwords.txt` (hashes of common passwords, to refuse them) | [SecLists](https://github.com/danielmiessler/SecLists) `Passwords/Common-Credentials/10k-most-common.txt` | MIT (notice kept in the file) |

## 5. ffmpeg

ffmpeg is LGPL or GPL depending on the build. We **never link or bundle it**. We call a user-installed
`ffmpeg` binary as a separate process over pipes, which is ordinary "mere aggregation". The Docker
image may include the distribution's ffmpeg package as a separate program. The image notes that ffmpeg
keeps its own license, and the image ships the ffmpeg license text.

## 6. Trademarks

"WiiM", "LinkPlay", "Squeezebox", "Subsonic", "DLNA" and "UPnP" are trademarks of
their respective owners. We use them only descriptively, to say what we are compatible with. We don't
use them in the project name or logo.
