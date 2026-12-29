# Brassy

> A self-hosted, MIT-licensed music server written in Go. It turns a folder of
> FLAC/MP3/etc. into a browsable library and plays it on network streamers. The
> first target is **WiiM** streamers; it is developed and tested on a **WiiM Pro
> Plus**.

![The album grid in the web UI](docs/images/albums.webp)

| An album                                                     | The player page                                                                       |
| ------------------------------------------------------------ | ------------------------------------------------------------------------------------- |
| ![An album page with its track list](docs/images/album.webp) | ![The player page with the format of the playing track](docs/images/now-playing.webp) |

The artists, albums and covers in these three screenshots are made up.

![The macOS desktop app showing an album that plays on Spotify](docs/images/desktop-spotify.webp)

The macOS desktop app controlling Spotify. The album is "Alone Together" by
Quidam; its cover belongs to its owners and is not covered by Brassy's licence.

## What it is

- **One binary** (`brassyd`) for macOS and Linux, amd64 and arm64. That includes
  a Raspberry Pi running 64-bit Raspberry Pi OS; 32-bit builds aren't made.
- You point it at one or more music folders. It scans them (including zip
  downloads from Bandcamp, played straight from the archive), reads tags and
  artwork, and builds a searchable library in SQLite.
- It comes with a **web UI** (Vue 3 + Tailwind) for browsing the library and
  running playback.
- A **macOS desktop app** (13 or later) shows the web UI in its own window and
  plays through a built-in player, gapless, with FLAC and MP3 heard on a Mac.
  The [user guide](docs/USER_GUIDE.md#desktop-app-macos) says where to get it
  and how to build it.
- The desktop app can also **control Spotify**: browse and search it next to
  your own library, and choose which device it plays on. This needs Spotify
  Premium and a Spotify developer app of your own. It can also run Soloist,
  Spotify's own receiver, to play on the Mac. Spotify plays the audio itself;
  Brassy never streams it. The [user guide](docs/USER_GUIDE.md#spotify) has the
  setup.
- It **drives WiiM streamers**. The queue lives on the server, playback is
  gapless, the original file bytes are streamed (bit-perfect output is to
  verify), and volume and transport control work from the web UI.
- It **serves several protocols** so other apps and devices can use the same
  library (see [docs/PROTOCOLS.md](docs/PROTOCOLS.md)):
  - UPnP AV / DLNA: a MediaServer, plus a control point that drives renderers
    (MVP)
  - Slimproto (Squeezebox protocol), for players with a built-in Squeezebox
    client such as WiiM's Squeezelite mode, with gapless playback that Brassy
    controls
  - OpenSubsonic API, for mobile and desktop apps such as Substreamer (tested),
    Symfonium or Feishin (to verify)

## Goals

1. Bit-perfect playback of local lossless files on a WiiM, with gapless
   playback.
2. Zero-config start: `brassyd --music ~/Music` and it works.
3. A fast library for 100k+ tracks, with incremental rescans and folder
   watching.
4. Clean architecture: protocol-agnostic core, with protocols as plug-ins.
5. MIT licensed and built clean-room: protocols are implemented from public
   specifications only. See [docs/LICENSING.md](docs/LICENSING.md).

## Non-goals (for now)

- Streaming Spotify, TIDAL or Qobuz audio to Brassy's players. The WiiM plays
  them natively.
- Internet radio, podcast feeds in the library, and a plugin ecosystem.
- DSP and room correction. Leave that to the device.
- Windows support. It will probably work, but it isn't tested.

## Documentation

| Document                                           | Contents                                                                                     |
| -------------------------------------------------- | -------------------------------------------------------------------------------------------- |
| [docs/USER_GUIDE.md](docs/USER_GUIDE.md)           | Installing, music folders, playing on a WiiM, in a browser or from apps, backups             |
| [docs/TROUBLESHOOTING.md](docs/TROUBLESHOOTING.md) | Players not found or not playing, firewalls, macOS Local Network permission, logins for apps |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)       | Components, data flow, sequence diagrams, concurrency model                                  |
| [docs/PROTOCOLS.md](docs/PROTOCOLS.md)             | Which protocols, why, and the implementation details                                         |
| [docs/DATA_MODEL.md](docs/DATA_MODEL.md)           | SQLite schema, scanner algorithm, album grouping rules                                       |
| [docs/API.md](docs/API.md)                         | REST + WebSocket API used by the web UI                                                      |
| [docs/AUTH.md](docs/AUTH.md)                       | User accounts and logins (`auth.enabled`): turning them on, app passwords, API tokens        |
| [docs/WEB_UI.md](docs/WEB_UI.md)                   | Frontend structure, views, UX                                                                |
| [docs/ROADMAP.md](docs/ROADMAP.md)                 | Milestones M0–M8 with acceptance criteria                                                    |
| [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md)         | Repo layout, tooling, testing against a real WiiM                                            |
| [docs/LICENSING.md](docs/LICENSING.md)             | Clean-room policy, dependency license allowlist                                              |
| [docs/FLAC_TIPS.md](docs/FLAC_TIPS.md)             | Inspecting and fixing FLAC tags with `metaflac`                                              |
| [docs/RELEASING.md](docs/RELEASING.md)             | How a release is cut                                                                         |
| [CONTRIBUTING.md](CONTRIBUTING.md)                 | Conventional Commits, branches, pull requests                                                |
| [CHANGELOG.md](CHANGELOG.md)                       | What changed in each release                                                                 |
| [BACKLOG.md](BACKLOG.md)                           | Ideas not yet scheduled, and those not planned                                               |
| [SECURITY.md](SECURITY.md)                         | What Brassy can reach, and reporting a vulnerability                                         |

## Quick start

Release downloads, the container image and the desktop app are covered in the
[user guide](docs/USER_GUIDE.md#install). To build from source
([prerequisites](docs/DEVELOPMENT.md#prerequisites)):

```sh
make build
./bin/brassyd --music ~/Music
# open http://localhost:8080, pick your player (or "This browser") in the device menu, press play
```

Network players are found with SSDP, so Brassy must run on the same network as
them (on Docker, use `--network host`). Playback has been tested on a WiiM Pro
Plus, but not yet on a WiiM Pro: see the capability table in
[docs/PROTOCOLS.md](docs/PROTOCOLS.md#wiim-capabilities-partly-verified-on-hardware).
The [user guide](docs/USER_GUIDE.md) covers the rest of the setup, and
[troubleshooting](docs/TROUBLESHOOTING.md) what to check when a player doesn't
show up.

## License

[MIT](LICENSE)

Brassy is an independent, unofficial project, with no affiliation to Spotify,
WiiM or the other companies whose products it works with, and no endorsement
from them. Their names and logos belong to their owners, and their terms apply
when you use their services. Notes on the experimental Spotify feature are in
[docs/LICENSING.md](docs/LICENSING.md#8-spotifys-private-api).
