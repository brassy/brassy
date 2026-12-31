# Architecture

## Principles

1. **Single static binary.** It is pure Go with no CGO, and the web UI is
   embedded with `go:embed`. `GOOS=linux GOARCH=arm64 go build` works out of the
   box. The macOS desktop app is a separate binary and the one exception (see
   [Desktop app](#desktop-app-desktop)).
2. **Protocol-agnostic core.** Library, playback and streaming know nothing
   about UPnP or Slimproto. Protocols are _adapters_ at the edges.
3. **The server owns playback state.** Players are thin, and every UI or app
   sees the same queue.
4. **Bit-perfect by default.** We stream the original file bytes unless the
   device can't play them.
5. **SQLite is the only state store.** There is one file, which makes backups
   trivial. WAL mode allows concurrent reads.
6. **Clean-room.** See [LICENSING.md](LICENSING.md).

## Component diagram

```mermaid
flowchart TB
  subgraph Clients
    WEB[Web UI<br/>Vue 3 + Tailwind]
    APPS[Subsonic apps]
    UPNPAPP[UPnP control apps<br/>WiiM Home / BubbleUPnP]
  end

  subgraph Brassy
    subgraph Frontends["Frontends (inbound)"]
      REST[REST /api/v1<br/>+ WebSocket events]
      SUB[OpenSubsonic /rest]
      CDS[UPnP MediaServer<br/>ContentDirectory]
    end

    subgraph Core
      LIB[Library service<br/>query · search · browse]
      PB[Playback service<br/>sessions · queue · state machine]
      DEV[Device registry]
      STR[Stream service<br/>direct · range · transcode]
      ART[Artwork service<br/>extract · resize · cache]
      BUS[(Event bus)]
      SCAN[Scanner<br/>walk · tags · fsnotify]
    end

    subgraph Drivers["Player drivers (outbound)"]
      UPCP[UPnP control point<br/>AVTransport · RenderingControl]
      SLIM[Slimproto server]
      LP[LinkPlay HTTP helper]
      BRW[Browser player<br/>HTML5 audio]
    end

    DB[(SQLite<br/>WAL + FTS5)]
    CACHE[(Artwork cache<br/>on disk)]
  end

  FS[(Music folders)]
  FF[[ffmpeg<br/>planned for M5]]
  WIIM[WiiM]

  WEB --> REST
  APPS --> SUB
  UPNPAPP --> CDS
  REST & SUB & CDS --> LIB
  REST & SUB --> PB
  PB --> DEV
  DEV --> UPCP & SLIM & LP & BRW
  UPCP <-->|SOAP + GENA| WIIM
  SLIM <-->|TCP 3483| WIIM
  LP -->|HTTPS| WIIM
  WIIM -->|HTTP GET /stream| STR
  STR --> FS
  STR -.->|transcode, not built| FF
  SCAN --> FS
  SCAN --> DB
  LIB --> DB
  PB --> DB
  ART --> CACHE
  PB & SCAN & DEV --> BUS
  BUS --> REST
```

## Components

### Config (`internal/config`)

- Merges defaults, `config.yaml`, `BRASSY_*` variables and flags with koanf. The
  precedence and the variable names are in the
  [user guide](USER_GUIDE.md#configuration), every setting with its default in
  [`deploy/config.example.yaml`](../deploy/config.example.yaml), and the data
  directory's location in [First run](USER_GUIDE.md#first-run). Device profiles
  (`profiles.*`) come with transcoding in M5.

### Scanner (`internal/scanner`)

- Walks the music dirs with `filepath.WalkDir` and a worker pool of size
  `GOMAXPROCS` for tag parsing.
- **Incremental:** it compares `(path, size, mtime)` with the DB and only parses
  new or changed files. Deleted files are pruned, and orphaned albums and
  artists are garbage-collected.
- **Missing roots:** a music folder that is missing, or empty although the
  library has tracks or imported playlists from it (an unmounted drive or
  share), is skipped with a scan error and keeps them, so their stars, play
  counts and playlist entries survive. A folder the scan can't read
  (permissions, I/O errors) keeps its tracks too. A missing subfolder of a
  present folder is a real deletion. A folder in `music_dirs` that doesn't exist
  at start is registered anyway, with a warning, so Brassy still starts.
- **A music folder inside another one** is scanned on its own: the outer
  folder's scan leaves it out, so its tracks and playlists belong to the inner
  folder only, also while that one is missing or switched off. Adding a folder
  inside a scanned one moves its tracks there, with the same IDs.
- **Watch mode:** fsnotify watches every directory of the switched-on music
  folders, and starts or stops watching a folder when it is added, removed, or
  switched on or off. Every 30 s it checks the switched-on folders: one that has
  gone (an unmounted drive) is no longer watched, and one that was missing and
  is back is watched and scanned. Events are debounced (about 2 s) and rescan
  only the affected directories. If fsnotify isn't reliable (NFS/SMB), it falls
  back to a periodic full scan.
- Reads tags, technical info (codec, sample rate, bit depth, channels, duration,
  bitrate), embedded art and folder art (`cover.jpg|folder.jpg|front.*`),
  ReplayGain and MusicBrainz IDs.
- Writes in batched transactions of 500 tracks, and emits `scan.progress` and
  `library.changed` events.
- Details are in [DATA_MODEL.md](DATA_MODEL.md#scan-algorithm).

### Store (`internal/store`)

- `modernc.org/sqlite` with WAL, `busy_timeout`, and `foreign_keys=ON`. One
  writer connection and a pool of reader connections.
- Migrations are embedded with goose. Queries are hand-written SQL. `sqlc` can
  be adopted later; it is MIT.

### Library service (`internal/library`)

- Read API: albums (sort and filter), artists, genres, years, folders, tracks,
  search (FTS5), "recently added" and "random".
- It is shared by REST, OpenSubsonic and ContentDirectory, so each adapter only
  maps the results to its own format.
- Matching names from another service (`Match`, for the Spotify page): an artist
  matches on `name_key`, among visible artists only. An album must be credited
  to that artist, so a title alone never matches ("Greatest Hits"), and a
  compilation matches under "Various Artists". A title equal under `name_key` is
  exact; failing that, one equal once trailing edition markers such as
  "(Remastered 2019)" or "- Deluxe Edition" are dropped is a possible match.
  "Live" is not a marker, as a live record is another album.

### Artwork service (`internal/artwork`)

- Extracts embedded or folder art, keys it by content hash, and resizes it on
  demand. Requested sizes snap up to 64, 128, 300, 600 or 1200 px; `size=0`
  serves the original. Originals and resized JPEGs are cached on disk under
  `data_dir/art/`. A dominant colour is computed at scan time for UI accents.
- Served at `GET /art/{id}?size=N&v=V` with `ETag` and long cache headers. An id
  can be reused after a rescan, so every URL the server hands out carries `V`,
  the first 12 characters of the image's hash, and a new image gets a new URL.

### Stream service (`internal/stream`)

- `GET|HEAD /stream/{trackID}` serves the original bytes through
  `http.ServeContent`, which gives Range support for free. It also sets the MIME
  type and the DLNA headers.
- Planned for M5 (not built): when the device profile says to transcode, run an
  ffmpeg subprocess and pipe its output into the response with chunked encoding,
  killing ffmpeg when the client disconnects (via the request context). Until
  then, any `fmt` other than `raw` answers `501`.
- Stream URLs carry a short session token (`?s=`) and a per-load sequence number
  (`&n=`) so the playback service can tell which queue item a renderer is
  fetching. The URLs remain unauthenticated on the LAN, because renderers can't
  send auth headers.

### Device registry (`internal/playback/devices.go`)

- Aggregates discovered players from all drivers into one list. Each player has
  an ID, name, driver, capabilities, online state and last-seen time.
- A WiiM can appear through UPnP and through Slimproto. Players at the same IP
  through these two drivers are linked as _twins_: each keeps its own session
  and queue, they share a name and a preferred driver (`settings.twin`,
  `settings.preferredDriver`, default Slimproto), and lists mark the twin not in
  use as `hidden`, with both under `endpoints`.

### Playback service (`internal/playback`)

- One **session** per target player. It holds the queue, current index, shuffle
  order, repeat mode, position and state.
- Each session runs in its own goroutine, an actor that reads from a command
  channel. This means there are no locks around queue state. Commands come from
  REST and the drivers' status callbacks.
- The queue is persisted to SQLite on each change, so it survives a restart and
  playback can be resumed.
- Play history and scrobble hooks fire at 50% of the track or 4 minutes,
  whichever comes first.

### ReplayGain (`internal/playback/replaygain.go`)

- Modes: off (the default), track, album, and auto, which uses album gain unless
  the queue is shuffled. A track without the chosen gain falls back to the other
  one. A preamp of up to ±15 dB is added, and clipping prevention (on by
  default) caps the gain so the tagged peak stays at full scale. The settings
  are kept in `kv` under `replaygain` and set on the Settings page.
- Each track's gain becomes one linear factor that the driver passes on:
  - Squeezelite players get it in the replay gain field of each `strm s`
    ([details](PROTOCOLS.md#the-driver-internalplayerslimproto)), which applies
    from the start of that track, so the level changes exactly at a gapless
    switch.
  - The browser player applies it with a Web Audio gain node.
  - UPnP renderers play without it. A volume offset would change the volume only
    after the renderer reports a gapless switch, so each track would start at
    the previous one's level, and the dB size of a WiiM volume step is not
    known.

### ListenBrainz (`internal/listenbrainz`)

- Reads `play_history` after a cursor kept in `kv` (with the token and user
  name) every 30 s, and posts new plays to `/1/submit-listens`, up to 100 a
  request and at most one request a second. The cursor moves only once
  ListenBrainz accepts the plays, so plays from players and Subsonic scrobbles
  alike are sent once, also after downtime.
- A 401 stops it until a new token is set; a 400 on a batch resends its plays
  one by one and skips those still refused; 429 and server errors are retried,
  after `X-RateLimit-Reset-In` if given.
- "Playing now" notifications are not sent.

### Player drivers (`internal/player/...`)

```go
// Player is implemented by every output driver (UPnP, Slimproto, browser, ...).
type Player interface {
    ID() string
    Info() PlayerInfo                    // name, model, driver, capabilities
    Capabilities() Capabilities          // formats, max rate/depth, gapless, volume range
    Load(ctx context.Context, item StreamItem, autoplay bool) error
    SetNext(ctx context.Context, item *StreamItem) error // nil clears; no-op if !Capabilities().Gapless
    Play(ctx context.Context) error
    Pause(ctx context.Context) error
    Stop(ctx context.Context) error
    Seek(ctx context.Context, pos time.Duration) error
    SetVolume(ctx context.Context, pct int) error
    SetMute(ctx context.Context, on bool) error
    Status() <-chan PlayerStatus         // state, current URI, position, volume — pushed by driver
    Close() error
}

type StreamItem struct {
    TrackID  int64
    URL      string     // absolute http://<advertise_ip>:<port>/stream/<id>?s=<token>
    MIME     string
    Meta     TrackMeta  // for DIDL-Lite / Slimproto META
    Duration time.Duration
}
```

- **upnp**: SSDP discovery, a SOAP client of our own, GENA subscriptions with a
  callback HTTP handler, and polling as a fallback. See
  [PROTOCOLS.md](PROTOCOLS.md#1-upnp-av--dlna).
- **slimproto**: a TCP server on port 3483, one goroutine per connection, and a
  binary codec.
- **linkplay**: not a `Player`. It is a decorator that adds WiiM-specific info
  and volume to a UPnP player.
- **browser**: a "virtual player" for the web UI's own `<audio>` element. Its
  state arrives over WebSocket.

### Frontends (`internal/server/...`)

- **rest**: JSON API and WebSocket for the Vue app. See [API.md](API.md).
- **upnpcd**: the MediaServer device description, ContentDirectory and
  ConnectionManager SOAP handlers, SSDP advertisement, and DIDL-Lite rendering.
- **subsonic**: the OpenSubsonic handlers under `/rest/*`.
- **web**: the embedded SPA, with a fallback to `index.html` for client-side
  routes.

### Event bus (`internal/events`)

- An in-process pub/sub with typed events (for example `player.state`,
  `queue.changed`, `device.online`, `scan.progress`, `library.changed`; the full
  list is in [API.md](API.md)).
- Subscribers have bounded buffers. Slow WebSocket clients lose old events but
  always receive the latest state snapshot (coalescing).

### Desktop app (`desktop/`)

- A macOS app, `Brassy.app`, separate from `brassyd` and its own Go module, so
  its cgo and Wails v3 stay out of the `brassyd` build. It is macOS only,
  because its player outputs through AudioQueue.
- It plays through the brassy/player Slimproto player in the same process.
  Brassy sees it as any Squeezelite player, `slimproto:<mac>`, and needs no
  change for it.
- Why Slimproto and not OpenSubsonic: Brassy owns the queue and controls a
  Slimproto player, so the app is one more device that the web UI's device
  picker, playback transfer and, later, multi-room sync work with. An
  OpenSubsonic client owns its own queue, and Brassy only serves it files.
  brassy/player also gives gapless, bit-perfect output (to verify) and shares
  the ReplayGain, seek and format handling of the WiiM path. The cost is that
  the app works on the LAN only (port 3483, no logins on Slimproto). Remote and
  phone use is left to third-party OpenSubsonic apps.
- Its window shows the web UI embedded from `web/dist/app`, served by a proxy on
  `http://localhost:<port>` (`desktop/internal/proxy`, port 47800 by default).
  The Wails asset server can't carry the events WebSocket, so the proxy forwards
  `/api/`, `/art/`, `/stream/` and `/healthz` to Brassy instead, and the page,
  its REST calls and the socket share one origin. The proxy refuses other Hosts
  and foreign Origins, rewrites Origin and Host to Brassy's so its cross-origin
  checks pass, and adds a `brassy-desktop-player` meta tag with the player id to
  `index.html`, which puts the UI in desktop mode (see [WEB_UI.md](WEB_UI.md)),
  and a `brassy-desktop-version` tag with the app's own version, which Settings
  → About shows beside the server's.
- The window opens whether or not Brassy is found. `desktop/internal/connect`
  finds the server (the saved one, Slimproto discovery, or an address typed in)
  and checks that `/healthz` answers 200 with `ok`, as a Brassy server does.
  Until it does, the proxy serves the connect page in place of the UI and
  answers the API with 503; the page polls `GET /desktop/status` and retries
  through `POST /desktop/connect`, which takes JSON only. Once connected, the
  proxy forwards to that server, the Slimproto player starts and the page
  reloads into the UI; the config is saved only then.
  `POST /desktop/spotify-only` makes the proxy serve the UI before that, with
  the API still at 503: the UI reads the mode from `/desktop/status` before it
  mounts, keeps to the routes that need no server, retries the connection
  itself, five times at most, and reloads once connected. The connect page stays
  at `/desktop/connect`. Errors that stop the app from starting (it is already
  running, the port is taken, the config is unreadable) show in a window of
  their own.
- Its settings (server, HTTP URL, player name and id, port) are JSON in the
  user's config directory, `Brassy/config.json`. An exclusive flock on
  `Brassy/lock`, taken before the config is read and held while the app runs,
  keeps a second copy from starting with the same player id, whatever port it is
  given.
- It can be a Spotify Connect speaker, or control one, through Spotify Soloist
  (`desktop/internal/soloist`; the protocol is in [PROTOCOLS.md](PROTOCOLS.md)
  §5). In launch mode the app runs the user-installed binary itself and binds
  its WebSocket to loopback, since the WebSocket has no authentication. It
  restarts Soloist after a crash, with a backoff of 1 s to 60 s, but not once
  the build has expired. Soloist runs on Apple Silicon Macs only. In connect
  mode the app connects to a Soloist the user runs, on this Mac or another host
  such as a Pi, and retries while it doesn't answer. Its status says when that
  address isn't loopback, so the UI can warn that anyone on the network can
  control it. Its snapshot carries the queue Soloist pushes, the upcoming
  tracks; the app asks for it once Soloist reports a sign-in, so the snapshot
  has one before the queue first changes. For a launched Soloist it also carries
  the format of the stream playing, read from Soloist's log (PROTOCOLS.md §5).
- `desktop/internal/spotify` keeps those settings in `Brassy/spotify.json`
  beside `config.json`, written readable by the user only since it holds the
  Soloist API key and the Spotify tokens, and serves them on the proxy under
  `/desktop/spotify/`, whether or not Brassy is connected:
  `GET /desktop/spotify/state` (the runner's status, whether a client ID is set
  and an account connected, and the account's playback and devices), `GET` and
  `PUT /desktop/spotify/settings` (the Soloist's mode, binary path, device name
  and address, the account's client ID, and `privateHome`, the switch for the
  private API below; the key is never sent back, only `hasApiKey`, a `PUT`
  without `apiKey` keeps it, and a section left out of a `PUT` keeps its
  settings), and `POST /desktop/spotify/soloist` (one Soloist command, from the
  commands in [PROTOCOLS.md](PROTOCOLS.md) §5 only). Changes take JSON only. A
  saved change to the Soloist settings replaces the runner; the new one starts
  once the old Soloist has exited. A launched Soloist keeps its data in
  `Brassy/soloist/` and its cache in the user's cache directory, and the device
  name defaults to "Brassy", which the state's devices, player and snapshot give
  as "This computer". `spotify.json` also keeps the last volume a launched
  Soloist reported (`soloist.volume`), which the next launch starts at. An
  unreadable `spotify.json` stops the app from starting, as an unreadable
  `config.json` does.
- The secrets in `spotify.json`, the Soloist API key, the account's token and
  the private API's, are sealed in its `sealed` field
  (`desktop/internal/secrets`): `{"v":1,"nonce":…,"data":…}`, AES-256-GCM over
  the JSON `{"apiKey":…,"token":…,"privateToken":…}` with the additional data
  `brassy-desktop spotify.json v1`. The key is derived with HKDF-SHA256 from
  this Mac's hardware UUID, `IOPlatformUUID`, read with `/usr/sbin/ioreg` once
  at start, so a copy of the file reveals nothing and is useless on another Mac.
  It doesn't protect against programs running as the user on this Mac. The other
  settings stay plain JSON. A file from before sealing, with the secrets in
  plain text, is read and saved again sealed at start. When the box can't be
  opened, on another Mac or after a change to it, the app logs a warning and
  starts with no API key and signed in to nothing. It keeps the box in the file,
  so a start that couldn't read the hardware UUID loses nothing, until a save
  changes the API key or a sign-in: a new or removed key, a connect, a
  disconnect while signed in, a new client ID, or signing in to or out of the
  private API. When the hardware UUID can't be read, the app logs it at start,
  loads sealed secrets as empty and refuses to save settings that hold secrets;
  it never writes them in plain text.
- The same package signs in to one Spotify account for the Web API, with OAuth's
  authorization code flow and PKCE (`golang.org/x/oauth2`), using the client ID
  of the user's own Spotify developer app; there is no client secret.
  `POST /desktop/spotify/authorize` answers the URL of Spotify's consent page;
  its `state` is good for one callback within 10 minutes. Spotify sends the
  browser back to `GET /desktop/spotify/callback` on `http://127.0.0.1:<port>`,
  the proxy's port, since Spotify allows plain http only on a loopback IP. The
  app exchanges the code and redirects to
  `http://localhost:<port>/settings#spotify`, the origin that holds the Brassy
  session, adding `spotify_error` when the sign-in failed. The scopes asked for
  are the playback ones (`user-read-playback-state`,
  `user-modify-playback-state`, `user-read-currently-playing`) and
  `playlist-read-private`, `playlist-read-collaborative`, `user-library-read`,
  `user-read-recently-played` and `user-top-read`, and the ones that change the
  library: `user-library-modify`, `user-follow-read`, `user-follow-modify`,
  `playlist-modify-public` and `playlist-modify-private`, and `ugc-image-upload`
  for a playlist's cover. A saved token loses its `scope`, so the grant is saved
  beside it in `spotify.json` (`account.scopes`, no secret), and the state's
  `account.reconnect` is true when a connected sign-in lacks one.
  `DELETE /desktop/spotify/account` forgets the token, and a new client ID drops
  it too. All Web API calls share one token source, which saves a refreshed
  token before it is used, since Spotify may rotate the refresh token and the
  old one then stops working.
- With an account connected, the app shows and controls its playback on any
  Spotify Connect device through a small Web API client of its own (`webapi.go`;
  the playback includes its context, the album or playlist it plays from):
  `POST /desktop/spotify/player/{action}` (play, which with `contextUri` and
  `offsetUri` starts that track inside the album, playlist or Liked Songs (the
  last to verify), with `contextUri` alone plays the album or artist from its
  start (to verify), with `trackUri` plays that track with no context, followed
  by up to 99 `nextUris`, and with `deviceId` on that Spotify Connect device
  even when no session exists, and with `positionMs` that far into the track (to
  verify), pause, next, previous, seek, volume, shuffle, repeat; all but next
  and previous set a state, so after a 5xx or a request that didn't get through
  they are sent once more) and `POST /desktop/spotify/transfer` (one device id;
  Spotify takes exactly one; Spotify answers a transfer of paused playback with
  a 500, so the web UI holds a paused track on the picked device and starts it
  there with play on Play), and `GET /desktop/spotify/queue` answers what is
  queued after the playing track, fetched from Spotify on each request and never
  by the poller. Ten routes change the library, add to the queue, edit a
  playlist or check the library, each needing a connected account (else 409)
  and, but for the check, a JSON body, with the errors above:
  `POST /desktop/spotify/queue` (`{uri, deviceId?}`, a track or episode; 204),
  `PUT` and `DELETE /desktop/spotify/library` (`{uris}`, 1 to 40 track, album,
  show, artist or playlist URIs, which Spotify saves or follows and removes or
  unfollows; 204), `GET /desktop/spotify/library/contains?uris=` (a comma list
  of the same, 1 to 40; `{saved: [bool]}` in the order asked),
  `POST /desktop/spotify/playlists` (`{name, public?}`, a name of 1 to 100
  characters; a private playlist unless `public` is true, though Spotify has
  made it public whatever is sent, see BACKLOG.md; 201 `{uri, name}`) and
  `POST /desktop/spotify/playlists/{id}/items` (`{uris}`, 1 to 100 track or
  episode URIs; 204). Four more edit a playlist the account owns:
  `PUT /desktop/spotify/playlists/{id}` (`{name?, description?, public?}`, at
  least one, a name of 1 to 100 characters, `""` clears the description; 204),
  `PUT /desktop/spotify/playlists/{id}/image` (`{jpegBase64}`, a JPEG of at most
  262,144 characters of base64, Spotify's limit, in a body of at most 300 KB;
  the app checks the length, the base64 and the JPEG's `FF D8` start before it
  sends the base64 to Spotify as `image/jpeg`, which Spotify answers 202 (to
  verify with a real account); 204),
  `DELETE /desktop/spotify/playlists/{id}/items` (`{uris, snapshotId?}`, 1 to
  100 track or episode URIs, removed by URI, and whether a URI held twice goes
  once or both times is to verify; 200 `{snapshotId}`) and
  `PUT /desktop/spotify/playlists/{id}/items`
  (`{rangeStart, insertBefore, rangeLength?, snapshotId?}`, positions of 0 or
  more, which moves `rangeLength` items, 1 by default, from `rangeStart` to
  before `insertBefore`; 200 `{snapshotId}`). A `snapshotId` makes Spotify edit
  that version of the playlist; Spotify's answer for a stale one is to verify,
  and the app takes a 400 or 409 to an edit that sent one as such and answers
  409 "The playlist changed, reload". A bad URI, list, cover, name or position
  answers 400. These need scopes the older sign-ins lack: while the sign-in
  lacks one the route needs (`user-library-modify`, or `user-library-read` for a
  check, for tracks, albums and shows (a show is saved this way since February
  2026, to verify with a real account); `user-follow-modify` or
  `user-follow-read` for artists; `playlist-modify-public` or
  `playlist-read-private` for playlists; both `playlist-modify-*` to create,
  add, edit, remove or reorder, and `ugc-image-upload` with them for a cover),
  it answers 409 "Reconnect Spotify to allow this" without calling Spotify.
  Spotify has no call to remove from or reorder the queue.
  `GET /desktop/spotify/search?q=&type=&offset=` answers a page of up to 10
  tracks, albums and artists matching `q` (`type` is a comma list of `track`,
  `album` and `artist`, all three by default; `offset` 0 to 1000), fetched on
  each request with no market (`from_token` drew an empty 403 from `/search`; to
  verify it was the cause); an empty or over-long (200 bytes) `q`, another type
  or a bad offset answer 400. Each page has `items`, `total`, `hasMore` and
  `next`, the offset its following page starts at: the page's offset plus the
  items Spotify sent, the null ones the app skips included.
  `GET /desktop/spotify/artist-albums?id=&group=&offset=` answers a page of up
  to 10 releases of that artist in `group` (`album`, `single`, `compilation` or
  `appears_on`; albums and singles when missing; else 400; `id` base62, else
  400; `offset` as for the search), fetched on each request with no market,
  since Spotify takes the account's country from the token there (to verify with
  a Development Mode token). `GET /desktop/spotify/track?id=` answers one track
  (`id` base62, else 400) with the URIs of its artists and album, fetched on
  each request: the Soloist reports a track by names only, and the web UI asks
  once per Soloist track so that the names link.
  `GET /desktop/spotify/context?uri=` answers the album, playlist, artist, show
  or Liked Songs (`spotify:user:<id>:collection`; the form Spotify sends is to
  verify; a playlist's legacy `spotify:user:<id>:playlist:<id>` form too) a
  playback plays from, also fetched on each request and never by the poller: its
  name, owner (and, for a playlist, `ownerId`, `snapshotId`, `description`,
  `public`, `collaborative` and `complete`, which is true when `tracks` holds
  every item of the playlist, none cut off at 500 or skipped, so that a track's
  index is its position there; to verify against a playlist of unplayable
  items), cover, link, the track count Spotify reports and its first 500 tracks
  in order, at most 10 pages of 50, and for an album its `releaseDate` and
  `copyrights` (`{text, type}`, `C` or `P`); other URIs answer 400. Spotify
  lists a playlist's items only for playlists the user owns or collaborates on:
  when it refuses a playlist, its items or Liked Songs with a 403 or 404, the
  answer has `tracks: null` and `unavailable` `restricted`, or `reconnect` while
  the sign-in lacks a scope that kind of list needs (the playlist scopes for a
  playlist, `user-library-read` for Liked Songs; an album, an artist or a show
  never). A `restricted` playlist is asked of the private API below, which fills
  `tracks`, `total` and an empty name, owner or cover; `complete` stays false. A
  show's `tracks` are its episodes (`/shows/{id}/episodes` for the account's
  market, at most 500, as many pages of 50), sorted newest first by release date
  since Spotify documents no order (believed newest first, so that the cap of
  500 keeps the newest; to verify), each with the show's name as `album` and,
  when it has no artist, as its artist; `owner` is empty, since Spotify no
  longer sends a publisher, and `total` is the episode count (to verify with a
  real account). An artist's tracks are always `restricted`, since Spotify no
  longer lists them for a developer app; the web page lists an artist's popular
  tracks from `artist-page` below, else from the Soloist (its `queue_changed`
  frames' `source: context` entries, collected as the playback advances; the
  list URI shape `spotify:list:<segment>:artist_<id>`, mapped to the artist, was
  seen on a real Soloist, the `previous` entries are to verify). Soloist's
  snapshot drops its queue when the context changes. Liked Songs' owner is the
  account's name, fetched then if the poller hasn't yet.
  `GET /desktop/spotify/recent` answers what played last (the Spotify page's
  home shows it), also fetched on each request and never by the poller:
  Spotify's last 50 played tracks (`/me/player/recently-played`), kept as the
  newest track of each album, playlist, artist or Liked Songs played, newest
  first, up to 9 `entries`, each with its `track`, `playedAt` and `context`
  (`uri`, `type`, `name`, `coverUrl`, `url`; a playlist played from the legacy
  form has the canonical `spotify:playlist:<id>` as its `uri` and counts as one
  context with it). The first entry has `context: null` when the last track came
  from no such context, and other tracks without one are dropped. Albums and
  artists take their name and cover from the track, so only a playlist costs a
  call (`/playlists/{id}` with `fields`), one each, kept in memory for the
  sign-in, at most 64; a playlist Spotify refuses stays unnamed for the sign-in,
  one it fails to send for that request, and a 429 leaves the rest unnamed.
  `?before=` (a unix-ms time, 400 otherwise) lists the plays before it, without
  a first entry for a track played from no context, and the answer's `before` is
  the time of the last play it read, to send for the next older entries; it is
  absent when Spotify answered fewer than 50 plays and all were read (that
  Spotify lists plays older than the latest 50 is to verify with a real
  account). While the sign-in lacks `user-read-recently-played` it answers
  `unavailable: "reconnect"` and no entries without calling Spotify.
  `GET /desktop/spotify/playlists?offset=`,
  `GET /desktop/spotify/saved-albums?offset=` and
  `GET /desktop/spotify/saved-shows?offset=` answer a page of up to 20 of the
  account's playlists (`/me/playlists`: `uri`, `name`, `coverUrl`, `owner`,
  `ownerId`, `spotifyOwned`, `collaborative`, `writable` (the account owns it or
  it is collaborative: tracks may be added), `total` from `items.total`, `url`),
  saved albums (`/me/albums`, no market; the album summary of a search) or saved
  shows (`/me/shows`: `uri`, `name`, `coverUrl`, `url`; to verify with a real
  account), and `GET /desktop/spotify/top-artists` the account's 20 most played
  artists of the last six months (`/me/top/artists`), as `{unavailable, page}`,
  with `unavailable: "reconnect"`, an empty page and no call while the sign-in
  lacks `user-top-read`. `offset` is 0 to 1000, else 400; the pages are those of
  the search, each fetched on each request.
  `GET /desktop/spotify/followed-artists?after=` answers the artists the account
  follows (`/me/following?type=artist`), 20 at a time, as `{unavailable, page}`
  with the same `unavailable` (here for `user-follow-read`, no call) and a
  cursor page `{items, total, hasMore, nextCursor}`: `after` is the last artist
  id of the page before (base62, else 400; none for the first page), and
  `nextCursor` is Spotify's `artists.cursors.after`, empty when Spotify's `next`
  is null. A 403 or 404 from Spotify for one of them answers an empty page, so
  that the other sections still show (what Spotify sends for playlists it owns
  is to verify). A 401, or a refresh token Spotify refuses, disconnects the
  account; a 403 means the account lacks Premium or isn't on the developer app's
  allowlist, unless it names a playback reason such as `NO_NEXT_TRACK`, which
  answers 409 as a 404 `NO_ACTIVE_DEVICE` does; a 429 answers 429 with Spotify's
  `Retry-After`. A poller fetches the playback and the devices only while the
  app asks: each `GET /desktop/spotify/state` renews a 10 s lease, the page's,
  or with `?mode=background` the background's (any other mode is the page's),
  and without one the Web API isn't called. Within the page's lease, the
  playback is fetched every 2 s while something plays and every 5 s otherwise,
  the devices every 15 s, and the account's name once. With only the
  background's, for the player bar on other pages, the playback is fetched every
  10 s while something plays and every 30 s otherwise, a failed fetch is tried
  again after 30 s, the devices every 60 s, so the page opens with them, and the
  name isn't fetched; until the devices are first fetched, the state answers
  them as `null` rather than an empty list. A page request after the page's
  lease ran out fetches the playback and the devices at once, and a background
  request after both leases ran out fetches the playback at once. In both, the
  playback is also fetched 0.5 s after the playing track should end. When the
  Soloist reports a new device name (it has signed in), the devices are fetched
  at once, then every 5 s while they lack that name, for at most a minute:
  Spotify lists a Soloist a moment after it signs in, and never one on another
  account. The web UI's output picker asks with the page's mode while it is
  open. After a command the playback is fetched at once, then every 0.5 s until
  it shows the change (for a transfer, the target device; otherwise any change
  of device, track, play state, shuffle, repeat or volume), for at most 4 s;
  after a transfer the devices are fetched once it shows. For 8 s after a
  command, an empty reading is dropped as stale, and so is one of the state from
  before it once the change has shown: Spotify can answer with nothing or the
  old device for a moment after a transfer. After a 429, from a poll, a command
  or the queue, nothing is fetched and commands, the queue and the library
  writes answer 429 without calling Spotify until `Retry-After` has passed. A
  device is marked as the Soloist when a connected Soloist has reported its name
  and the device has it.
- `GET /desktop/spotify/made-for-you` (private API, experimental; `private.go`)
  answers the playlists of the "Made for …" section on the account's Spotify
  Home, which the Web API doesn't give developer apps. It sends the token of the
  sign-in below to Pathfinder, the undocumented API behind Spotify's own apps,
  only while `privateHome` is true. It always answers 200 with
  `{unavailable, items}`, the items in the shape of `/playlists`: `unavailable`
  is empty, `off` (nothing was sent), `signin` (no usable sign-in), `refused` (a
  401 or 403) or `failed` (anything else, with Spotify's message in the log).
  Whatever Pathfinder answers, both sign-ins stay and the Web API isn't held
  off. The query's persisted hash can be replaced with the environment variable
  `BRASSY_SPOTIFY_HOME_HASH`. Pathfinder refuses a developer app's token with a
  403 and takes the desktop client's without a `client-token` header (both seen
  2026-12-26).
- The same switch and sign-in list a playlist the Web API refuses, through the
  persisted query `fetchPlaylist` (`private_playlist.go`; seen working
  2026-12-26; `BRASSY_SPOTIFY_PLAYLIST_HASH` replaces its hash). Episodes are
  skipped, a track is `explicit` when its `contentRating` label is `EXPLICIT`
  (to verify), at most 500 items are read in at most 5 requests, and any failure
  is logged and leaves the playlist `restricted`.
- `GET /desktop/spotify/artist-page?id=` (`id` base62, else 400) answers what
  the Web API doesn't give of an artist, as
  `{unavailable, tracks, playlists, featuring, related}`: its popular tracks,
  its own playlists, others' playlists with its songs, and the artists its fans
  also like. `unavailable` is as for `made-for-you`. One persisted query,
  `queryArtistOverview`, brings all four (`private_artist.go`; seen working
  2026-12-26; `BRASSY_SPOTIFY_ARTIST_HASH` replaces its hash); a list of another
  shape comes empty. The route is apart from `context`, which the home asks for
  every recently played artist.
- Requests to the private API are kept few (`private_cache.go`), for the Home,
  playlists and artists alike: one at a time, an answer kept for 30 minutes and
  a failure for 5, in memory and per sign-in, and after a 429 none until
  `Retry-After` has passed. Nothing polls it: only an opened page asks.
- The private API has a sign-in of its own (`private_auth.go`), apart from the
  account's: OAuth's device code flow with the client ID of Spotify's desktop
  app. `POST /desktop/spotify/private/signin` answers `userCode`,
  `verificationUri`, `verificationUriComplete` (may be empty) and `expiresAt`,
  and the app then waits for the approval in the background; a new `POST`
  replaces a sign-in still waiting. `GET` on the same path answers
  `{status, signedIn}`: `status` is how the last sign-in stands, `pending`,
  `approved`, `expired`, `denied`, `failed` (anything else that ended it, with
  the reason in the log) or empty when there was none, and `signedIn` is whether
  a token is saved, which a new sign-in leaves in place until it is approved.
  `DELETE /desktop/spotify/private/account` forgets the token and stops a
  sign-in still waiting. The token is refreshed and saved as the account's is.
- A device whose Web API name is its id gets the name its receiver gives on the
  LAN (`desktop/internal/connectname`): an mDNS browse for
  `_spotify-connect._tcp` and each receiver's ZeroConf `getInfo`, in the
  background, at most once every two minutes, with the names kept for the app's
  lifetime (PROTOCOLS.md §5, "Device names from the LAN").
- The app's window drops a click on a link that asks for a new window, so in
  desktop mode the page sends such links (`openLinksInBrowser` in
  `web/src/lib/desktop.ts`) to `POST /desktop/open` with `{url}`
  (`desktop/internal/links`), which opens them in the default browser: https
  URLs only, else 400.
- The media keys, headset buttons and the macOS Now Playing widget control what
  the player bar shows (`desktop/internal/nowplaying`). The page decides: it has
  the source the bar shows, the login and the actions, while Go holds no session
  and the Slimproto client has no pause or metadata. Go only bridges to the
  MediaPlayer framework (`MPNowPlayingInfoCenter`, `MPRemoteCommandCenter`,
  through cgo and Objective-C, every call on the main queue). The page in
  desktop mode opens one WebSocket, `GET /desktop/nowplaying`, which carries the
  state up and the commands down; the Wails JS runtime isn't served to a page
  loaded from the proxy. A newer page replaces an older one, which is closed
  with code 4000 and doesn't reconnect. When the page goes, sends a `null`
  title, or the app quits, Now Playing is cleared and playback reported stopped;
  with no page, a command answers "no actionable item". The page sends, on a
  change rather than on clock ticks, since macOS moves the position on by
  itself:

  | Field        | Meaning                                                        |
  | ------------ | -------------------------------------------------------------- |
  | `type`       | `"state"`                                                      |
  | `title`      | string, or `null` to clear Now Playing                         |
  | `artist`     | string                                                         |
  | `album`      | string                                                         |
  | `durationMs` | the track's length; 0 when unknown                             |
  | `positionMs` | the position when sent                                         |
  | `sentAt`     | `Date.now()` when sent; the trip's time is added while playing |
  | `playing`    | whether it plays; playback rate 1 or 0                         |
  | `canSeek`    | whether the widget's scrubber is enabled                       |
  | `disabled`   | every command disabled, as the bar's buttons are               |
  | `art`        | `{"brassyId": id}` or `{"spotifyUrl": url}`, or left out       |

  Go refuses a message of any other shape, and sends back `{"cmd": …}`:
  `toggle`, `play`, `pause`, `next`, `previous`, or `seek` with `positionMs`.
  The app's menu bar (`desktop/menu.go`) uses the same socket, and adds `open`
  with `page`, one of the UI's route names; the page runs it even while the
  playback commands are disabled, and ignores a name it doesn't know. Skip, seek
  forward and back, rating, like, dislike and bookmark are disabled, so the
  widget shows no dead buttons. Go fetches the artwork itself, never a URL as
  the page gives it: Brassy art from the proxy's own `/art/{id}?size=600` on
  loopback, Spotify art only over https from Spotify's image hosts (`i.scdn.co`,
  `mosaic.scdn.co` and three on `spotifycdn.com`; which of them serve covers is
  to verify). Another host's art is dropped and the text kept, and a redirect is
  followed only to those hosts. A fetch has 5 s and 4 MiB, the last image is
  kept for reuse, and a change of art cancels the fetch under way. Which keys
  reach the app while its window is hidden or minimised, and AirPods' and wired
  headsets' events, are to verify.

## Key flows

### Startup

1. Load config, open the DB and run migrations.
2. Start the HTTP server, the event bus and the stream service.
3. Start the scanner: a quick incremental pass in the background, and watching
   if enabled.
4. Start the drivers: SSDP search for renderers, and the Slimproto listener if
   enabled.
5. Start SSDP advertising for the MediaServer if enabled.
6. Restore persisted sessions. They stay paused and are not auto-played.

### Play an album on the WiiM from the web UI

```mermaid
sequenceDiagram
  participant UI as Web UI
  participant API as REST
  participant PB as Playback session (WiiM)
  participant CP as UPnP control point
  participant W as WiiM
  participant S as Stream service

  UI->>API: POST /api/v1/sessions/{wiim}/queue {albumId, mode:"replace", play:true}
  API->>PB: cmd ReplaceQueue + Play(0)
  PB->>CP: Load(item0, autoplay)
  CP->>W: SetAVTransportURI(url0, DIDL0)
  CP->>W: Play
  W->>S: GET /stream/101?s=tok (Range: bytes=0-)
  S-->>W: 200/206 audio/flac (original bytes)
  W-->>CP: GENA LastChange TransportState=PLAYING
  CP-->>PB: status PLAYING uri0
  PB->>CP: SetNext(item1)
  CP->>W: SetNextAVTransportURI(url1, DIDL1)
  PB-->>UI: WS player.state / queue.changed
  Note over W: end of track 0, gapless switch
  W->>S: GET /stream/102?s=tok
  W-->>CP: LastChange CurrentTrackURI=url1
  CP-->>PB: status uri1
  PB->>PB: index = 1
  PB->>CP: SetNext(item2)
```

### Scan

```mermaid
sequenceDiagram
  participant W as Walker
  participant P as Parser pool
  participant DB as Store
  W->>DB: load (path,size,mtime) index
  loop each file
    W->>W: unchanged? skip
    W->>P: changed/new path
  end
  P->>P: read tags + tech info + art hash
  P->>DB: batch upsert tracks (tx per 500)
  W->>DB: delete missing paths
  DB->>DB: rebuild album/artist aggregates, GC orphans, FTS refresh
  DB-->>W: emit library.changed (bump SystemUpdateID)
```

## Concurrency model

| Goroutine(s)                                           | Owns                                             |
| ------------------------------------------------------ | ------------------------------------------------ |
| HTTP server (stdlib, one per request)                  | Nothing. Only calls services                     |
| Scanner coordinator plus N parser workers              | Scan state. Writes go through a single DB writer |
| One actor per playback session                         | That session's queue and state                   |
| One per UPnP device (subscription renewal and polling) | Device connection state                          |
| One per Slimproto connection                           | Socket                                           |
| Event bus dispatcher                                   | Subscriber list                                  |

Cancellation uses `context.Context` throughout, and shutdown is graceful on
SIGINT and SIGTERM: stop accepting connections, unsubscribe GENA, send `BYE` to
players, and checkpoint the WAL.

## Networking notes

- `advertise_address` is auto-detected as the first private IPv4 address on an
  up, non-loopback interface, trying Ethernet and Wi-Fi first and Docker, VPN
  and Tailscale last. It can be overridden in config. It is used in every URL we
  hand to a device.
- Discovery needs multicast and broadcast, so containers and VMs need the host's
  network ([details](TROUBLESHOOTING.md#no-players-in-the-device-menu)).
- On macOS, the first run prompts for "Local Network" permission
  ([details](TROUBLESHOOTING.md#macos-local-network-permission)).

## Security

- Logins are optional (`auth.enabled`, off by default for trusted LANs). When
  on, the web UI, `/api/v1` and `/rest` need a Brassy account: argon2id password
  hashes, session cookies stored as SHA-256 hashes in `login_session`, API
  tokens, and per-app passwords for Subsonic apps (encrypted with `secret.key`,
  because the token login needs the plain password). Cookie requests pass
  `http.CrossOriginProtection`, failed logins are rate-limited per IP and
  username, and the first admin needs a setup code from the server log. Details
  in [AUTH.md](AUTH.md).
- `/stream` and `/art` must stay reachable by renderers without auth.
  Unguessable session tokens and the `lan_only` option (on by default: refuse
  HTTP requests, SSDP searches, Slimproto players, discovery and command-line
  connections from addresses that are not loopback, private or link-local) limit
  exposure.
- Never serve paths outside `music_dirs`. Tracks are always resolved by ID,
  never by a client-supplied path.
- The music folders are read-only to Brassy: files and zip archives are only
  opened for reading, and tags, artwork and playlists are never written back.
  Everything Brassy writes (the database and the artwork cache) goes to
  `data_dir`.

## Repository layout

See [DEVELOPMENT.md](DEVELOPMENT.md#repository-layout).
