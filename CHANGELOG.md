# Changelog

All notable changes to this project are documented here. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project
adheres to [Semantic Versioning](https://semver.org/).

Commit types map to sections as described in
[CONTRIBUTING.md](CONTRIBUTING.md#commits).

Entries are curated, not a dump of the git log: one line each, leading with what
the user sees or does differently, under 25 words. Internals and refactors don't
get an entry.

## [Unreleased]

### Added

- Homebrew installs the server with `brew install tallica/tap/brassyd` and the
  desktop app with `brew install --cask tallica/tap/brassy`.
- Releases carry a SHA-256 checksum for the Brassy.app zip.

### Changed

- The Brassy.app zip is named `brassy_<version>_macos_arm64.zip`, matching the
  server archives; it was `Brassy-<version>-macos-arm64.zip`.

### Fixed

- The Spotify app lists the desktop app's Soloist as "Brassy", not "This
  computer", which Brassy.app itself still shows unless you name it.
- Settings shows the desktop app's version in the same format as the server's,
  without a leading "v".
- A damaged WAV or M4A file no longer stops the server during a scan; if
  unreadable, it is listed with the scan errors.
- An imported playlist is kept when its file or folder can't be read during a
  scan; it was deleted.
- Imported playlists are kept when the drive of a music folder that holds only
  playlists is not mounted; they were deleted.
- Imported playlists are kept when the drive of a music folder inside another
  music folder is not mounted; scanning the outer folder deleted them.
- The tracks of a music folder inside another music folder stay with it. They
  could be deleted, with their stars and play counts, when its drive was not
  mounted, and they stayed visible when the inner folder was switched off.
- Removing a music folder also removes the playlists imported from it. Playlists
  left behind by earlier versions go with the next full scan.
- Rescans no longer read every file of a music folder inside another one again.
- Files moved to a NAS recycle folder no longer appear in the library while
  Brassy watches for changes.
- Turning shuffle off after moving playback to another player restores the
  original order.
- Album covers stored inside zip archives come back after the artwork cache is
  cleared.
- A cover that fails to load is no longer cached by browsers as missing for a
  year.
- The API answers 400, not 500, for an invalid cursor when listing artists.
- The desktop app no longer connects to an address that doesn't answer like a
  Brassy server.
- A track that couldn't be saved completely during a scan is tried again on the
  next one.
- A player that drops and reconnects quickly no longer shows as offline or stops
  playing.
- The queue no longer stalls when a track ends while the server is busy.
- Pause and other controls no longer hang for up to 40 seconds when a player
  won't resume at the saved position.
- Space presses the button you tabbed to instead of playing or pausing.
- Starring, rating, or turning a music folder on or off no longer reloads
  Spotify's lists.
- The accent colour adapts as soon as you switch between light and dark.

### Security

- Sending many login attempts at once no longer gets around the limit on failed
  logins.
- Signing out a session, deleting a token or user, or changing a password now
  also ends its live connection.
- Cover images over 64 megapixels are skipped, which limits the memory a scan
  needs.

## [0.17.1] - 2026-12-29

### Changed

- GitHub Actions builds the Brassy.app that releases carry, from the tagged
  source, instead of it being built and uploaded by hand.

## [0.17.0] - 2026-12-29

### Added

- The Now Playing page lists the album's tracks below the cover, with the
  playing one marked; click one to play the album from there.
- Explicit songs and episodes from Spotify have an "E" badge beside their title.
- Spotify album pages end with the release date and copyright notices.
- Spotify's logo shows with its content, and in the player bar opens the playing
  track in Spotify.
- The desktop app's menu bar opens Settings and the main pages, controls
  playback and links to the docs, and **About Brassy** shows the icon, version
  and links.

### Changed

- In lists with covers, the playing track's marker is beside its title instead
  of over the cover.
- On Spotify album cards, the badge for an album in your library is below the
  text instead of on the cover.
- `make desktop` builds `bin/Brassy` instead of `bin/brassy-desktop`, so the
  menu bar says Brassy.

### Fixed

- An album stored in several formats lists each track once, in the best format,
  instead of once per format. The other files stay in Folders.
- Seeking in a FLAC track no longer lands in the wrong place now and then.
- Format badges in track lists and the player bar are centred in their row.

## [0.16.0] - 2026-12-26

### Added

- Experimental, off by default: Daily Mixes, other people's playlists and fuller
  artist pages in the desktop app. Spotify may restrict accounts that use it.

### Fixed

- In the desktop app, links to other sites, such as **Open in Spotify**, open in
  your browser instead of doing nothing.

## [0.15.0] - 2026-12-21

### Added

- On the Spotify page, albums and artists already in your library are marked,
  with a link to your own copy and a button to play it.
- Back and forward arrows in the top bar, and ⌘[ and ⌘], step through the pages
  you visited, which the desktop app had no way to do.
- On the Spotify queue, a click on an upcoming track skips ahead to it, and each
  track has the menu to queue, save or add it to a playlist.
- The desktop app can play Spotify without the Brassy server: **Use Spotify
  only** on its connect page, until the server answers.

### Changed

- Playlist cards look like album cards: hovering one shows a round Play button
  on its cover, in place of the menu in its corner. Play next, Add to queue and
  Add to playlist are on the playlist's own page.

### Fixed

- The Play button on a library album card sits on the bottom right of the cover,
  as on Spotify's cards, instead of hanging over its lower edge.
- Every menu, including the play menu on tracks and folders and the output
  device picker, closes on Escape and gives focus back to its button.
- A Spotify cover that fails to load shows the placeholder disc instead of a
  broken image.

## [0.14.0] - 2026-12-20

### Added

- On the Spotify page, an artist lists its singles and EPs, compilations and the
  releases it appears on apart from its albums.
- Spotify album cards in search, saved albums and recently played name their
  artists, and a click on a name opens that artist.

### Fixed

- Spotify controls respond at once, and quick repeated presses reach Spotify in
  order, the last one winning, rather than flipping back or pausing twice.
- Spotify play, pause, seek, volume, shuffle and repeat are sent once more when
  Spotify fails them for a moment, instead of showing an error.

## [0.13.0] - 2026-12-19

### Added

- Release archives include THIRD_PARTY_NOTICES.md, the licences of the Go
  modules linked into `brassyd` and the npm packages in its web UI.
- Brassy.app includes THIRD_PARTY_NOTICES.md, the licences of the Go modules it
  links.
- Brassy.app answers headphone and keyboard media keys and shows its track in
  the macOS Now Playing widget.
- In a browser, media keys and the browser's media controls skip tracks and seek
  This browser's playback.
- `SECURITY.md` says how to report a vulnerability privately.
- Releases on GitHub carry their notes from this changelog.
- Your Spotify recently played and playlists on the Home page.
- The Spotify home can show older recently played items.
- On the Spotify page, the sidebar lists Playlists, Liked Songs, Albums, Artists
  and Podcasts, each a full page; narrow windows show them as tabs.
- The Spotify page's Artists section lists the artists you follow.
- The Spotify page has a Podcasts section: your saved shows, each with its
  episodes.
- On the Spotify page, you can remove tracks from a playlist you own and drag
  them into a new order.
- On the Spotify page, you can change the cover of a playlist you own.
- On the Spotify page, you can rename a playlist you own, change its
  description, and delete it.
- On the Spotify page, a track can be added to one of your playlists, or to a
  new one.
- On the Spotify page, an album's header saves it to your library, and an
  artist's or playlist's header follows it.
- On the Spotify page, a menu on each track adds it to the queue and saves it to
  or removes it from Liked Songs.
- On the Spotify page, playlists, Liked Songs and an artist's popular tracks
  show each track's album, in its own column where the list is wide enough and
  under the title otherwise; the album name opens that album.
- An album card's Play button turns into Pause while that album plays, and stays
  visible while it plays or is paused, so it can be paused and resumed from the
  card; on the Spotify page this covers playlists, artists and recently played
  too.
- The player bar's speaker button mutes and unmutes Spotify too, by setting its
  volume to 0 and back to the last level.
- In the desktop app with Spotify connected, the search box in the top bar
  searches the library and Spotify for songs, albums and artists, with Spotify's
  results below the library's; a song plays on the picked output.
- Open an album or artist from a Spotify search result and play it: an album
  lists its tracks, an artist its albums; Back returns to the search.
- In the desktop app with Spotify connected, the search box lists your recent
  searches when focused empty, each with where it searched; a search is
  remembered when you press Enter or use one of its results.
- On the Spotify page, a home button beside an opened album or artist returns to
  the home.
- In the desktop app with Spotify connected, the search page has All, Library
  and Spotify buttons to pick where to search, and a search that starts with
  `spotify:` or `lib:` searches only Spotify or only the library.
- On the Spotify page, the artist and album names in a song, the queue, the
  playing context and the now-playing track open that artist or album.
- A user guide (`docs/USER_GUIDE.md`) and a troubleshooting page
  (`docs/TROUBLESHOOTING.md`).
- A music folder that comes back, such as a drive mounted after Brassy started,
  is scanned and watched within about 30 seconds, without a manual rescan.
- Plays can be sent to ListenBrainz: paste a user token under Settings →
  ListenBrainz. Every play is sent, from players, the browser and Subsonic apps,
  and plays made while offline are sent later.
- Subsonic apps can browse one music folder at a time: the artist, album,
  random, genre, starred and search lists take a `musicFolderId`.
- A macOS desktop app (`make desktop-app`), with its own icon, that shows the
  web UI in its own window and plays through a built-in Slimproto player, listed
  as "This computer". When it can't find Brassy, or the saved server doesn't
  answer, its window says so, keeps trying and takes a server address. Settings
  → About shows the app's version beside the server's. It plays FLAC, WAV, AIFF,
  MP3, Ogg Vorbis, AAC and ALAC.
- The desktop app can run Spotify Soloist, Spotify's Connect receiver, so this
  Mac shows up in the Spotify app as a speaker, named "This computer" by
  default, or connect to a Soloist running elsewhere. Soloist 2.0.0.1 or newer
  is installed separately; the app hands it the API key with `setup-api-key`.
- The desktop app can connect your Spotify account, with the client ID of your
  own Spotify developer app. It seals the Spotify sign-in and the Soloist API
  key in `spotify.json` with a key tied to this Mac; after moving to another
  Mac, connect Spotify and enter the API key again.
- In the desktop app, a Spotify page shows what plays on your Spotify account
  and on Soloist. The controls are in the player bar.
- When Spotify needs a permission it wasn't given, the Spotify page and Spotify
  settings ask for it with an **Allow access** button.
- In the desktop app, the Spotify page shows the album, playlist or Liked Songs
  that plays, with its running time and its tracks, the playing one marked;
  click a track to play it there. The player bar's track opens it.
- An album, playlist, Liked Songs or artist opened on the Spotify page looks
  like the one that plays: the same header with its owner, track count and
  running time, plus a Play button when it isn't what plays and a Resume button
  when it plays but is paused; with a connected account, an artist that plays
  also lists its albums.
- In the desktop app, the Spotify page lists an artist's popular tracks while
  Soloist plays them, from the tracks Soloist reports as played and queued (to
  verify); Spotify gives apps no such list. The rows only show; they don't play.
- Spotify albums in search results and in an artist's albums show a Play button
  on hover, like albums in the library.
- The desktop app answers what played last on Spotify at
  `GET /desktop/spotify/recent`: the last track and the last track of up to 8
  other albums, playlists, artists or Liked Songs.
- In the desktop app, the Spotify page shows your recently played, playlists,
  saved albums and top artists. Click one to open it, or hover and press Play.
  What plays shows after a click on the player bar's Spotify track.
- In the desktop app, the Devices page lists your Spotify Connect devices, such
  as the WiiM, below Brassy's players, and moves Spotify's playback between
  them. A device that Spotify's Web API reports only by its id shows its real
  name, asked of the device on the local network, or else its type, such as
  "Receiver". The Soloist's state shows on its device row. With nothing playing
  on Spotify, it and the output picker mark the device Spotify starts on,
  Soloist unless you pick another one; a paused Soloist track shows on the
  Spotify page, and picking Soloist puts it in the player bar.
- In the desktop app, the player bar shows and controls Spotify while it plays,
  on any page. Starting Brassy pauses Spotify and playing Spotify pauses Brassy,
  so the two never play at once.
- In the desktop app, the queue page shows what plays next on Spotify while the
  player bar shows Spotify.
- In the desktop app, the output picker also lists your Spotify Connect devices.
  It marks one choice, which the player bar controls: picking a Brassy player
  shows Brassy in the bar, and picking a Spotify device moves Spotify's playback
  there, playing or paused as it was (with nothing playing, the held track
  moves), and shows Spotify. While it shows Spotify, Brassy's player says that
  Brassy plays there.
- In the desktop app, starting Brassy while the player bar shows Spotify says
  which player it plays on.
- In the desktop app, the player bar shows the quality of what plays on a
  Soloist the app runs, such as `FLAC 44.1` or `OGG 160k`, from Soloist's log.
- In the desktop app, the Devices page and Spotify settings say that each
  device's audio quality, Lossless included, is set in the Spotify app;
  Spotify's APIs offer no way to set it.
- M4A files (AAC and ALAC) play and seek on Squeezebox-protocol players that
  support them, such as a WiiM in Squeezelite mode, also when the file keeps its
  index after the audio.

### Changed

- **Breaking:** the project is now Brassy (`github.com/brassy/brassy`). The
  server binary is `brassyd` (was `musicd`); the systemd unit, launchd label
  (`io.github.brassy.brassyd`) and container image (`ghcr.io/brassy/brassyd`)
  are renamed to match. Env vars use `BRASSY_` (was `MUSICD_`); data lives in
  `…/brassyd` with `brassy.db`; the default server name is `Brassy`. Sessions,
  API tokens (`brassy_` prefix) and app passwords from before the rename no
  longer work: sign in again and create new ones. The web UI's saved theme,
  player choice and recent searches start fresh once.
- Album cards highlight on mouse hover, like artist, folder and track rows.
- Players and Spotify Connect devices show an icon for their kind (computer,
  phone, speaker, streamer and so on) in the Devices page and the output picker.
  For Brassy's own players the kind is guessed from the name, model and
  manufacturer.
- Building from source needs Go 1.27.5 or later.

### Fixed

- The player menu shows the move-playback button on players with a long model
  name, where it was pushed out of view.
- An album no longer shows another album's cover, which a browser, Subsonic app
  or WiiM that had cached an older library's artwork could do.
- With `lan_only` on, Brassy refuses UPnP event notifications from outside the
  local network, as it already did for streams, artwork, UPnP browsing and
  Slimproto.
- The accent colour taken from the artwork no longer comes out nearly white on
  the dark theme or nearly black on the light one, and a colourless cover uses
  the default accent. It follows Spotify's artwork too.
- On a WiiM's Squeezelite side, Brassy notices when Spotify Connect or another
  input takes the WiiM, and lets go of it as it does on the UPnP side. It used
  to show its track still playing, silently, until the end of the track, and
  starting it again on the WiiM did nothing. A WiiM whose Squeezelite client
  reconnects while Spotify plays on it is no longer taken back from Spotify.
- A player that was paused when Brassy stopped no longer starts playing when it
  reconnects. A WiiM reports playing after a restart even when it had been
  paused.
- Stopping playback just after a player reconnects holds. The player's report of
  what it still played before used to start the track again.
- After a Brassy restart, the player bar no longer switches to a WiiM's UPnP
  side, showing its old track, before the WiiM's Squeezelite player reconnects.
  Brassy now waits 45 s after starting, not 8 s, before the UPnP side stands in.
- After a Brassy restart, a WiiM in Squeezelite mode starts the track again
  where its sound stopped, instead of staying silent for as long as it had
  buffered and then skipping ahead. A WiiM goes silent as soon as its stream is
  cut, but reports playing on.
- A track start or seek on a Squeezebox-protocol player is no longer sent twice.
  The resend meant for a player that ignores a start could fire milliseconds
  after the start, so the player stopped and started the stream twice.
- Brassy starts when a music folder given with `--music` or `music_dirs` doesn't
  exist, such as a drive that mounts late. The folder shows as "Not found" in
  Settings until it is back.
- On the Albums and Genre pages, an album's Play button no longer covers its
  title on hover.
- Home no longer tells a user who isn't an admin to add a music folder in
  Settings, which only an admin can do. It asks them to ask an admin instead.
- Seeking in a WAV or AIFF track on a Squeezebox-protocol player lands on the
  exact position instead of playing noise, and seeking in an Ogg Vorbis track
  lands within a fraction of a second of it instead of stopping playback.
- WAV and AIFF tracks on a Squeezebox-protocol player are sent as raw samples
  with their format, for players that don't read the file's header themselves. A
  WiiM skipped them after a second. The stream also stops before tags stored
  after the audio, which played as a burst of noise at the end of an AIFF track
  after a seek.

## [0.12.0] - 2026-12-02

### Added

- Music folders can be switched off in Settings. A switched-off folder's tracks,
  and albums and artists with no other tracks, are hidden from the web UI, UPnP
  and Subsonic apps, while their stars, play counts and playlist entries are
  kept for when it is switched back on. Settings marks a folder that can't be
  found.

### Fixed

- When a music folder is missing or empty during a scan (an unmounted drive or
  network share), musicd keeps its tracks and reports an error, instead of
  removing them along with their stars, play counts and playlist entries. A
  folder it can't read keeps its tracks too.
- A music folder added in Settings is watched for changes straight away, not
  only after a restart.

## [0.11.0] - 2026-12-02

### Added

- `musicd -healthcheck` asks a running musicd for `/healthz` and exits 0 or 1,
  using the same config file, `MUSICD_*` variables and flags as the server. The
  Docker images run it as their `HEALTHCHECK`, so `docker ps` shows whether
  musicd is healthy.
- Service files for running musicd in the background: a systemd unit
  (`deploy/musicd.service`), a launchd agent for macOS
  (`deploy/io.github.tallica.musicd.plist`) and a Compose file
  (`deploy/compose.yaml`). Release archives include them.
- `musicd user add|passwd|list|delete` manages user accounts from the command
  line, including in a container with `docker exec`. The command never migrates
  an existing database, because a server may be running on it: if the database
  is from another musicd version, it stops and says to use the binary of the
  running server.
- Logins for `/api/v1` and its WebSocket with `auth.enabled: true` (see
  [docs/AUTH.md](docs/AUTH.md)): session cookies and API tokens, an admin role
  for scans, settings and system information, account endpoints under `/auth`,
  `/me` and `/users`, a one-time setup code in the log for the first account,
  limits on failed logins, and refusal of cross-site requests.
- With `auth.enabled: true`, OpenSubsonic apps log in at `/rest` with a musicd
  account and an app password (as `p`, `p=enc:` or `t` and `s`), or with an API
  token as `apiKey`. The `subsonic.username`, `subsonic.password` and
  `subsonic.api_key` settings are then ignored with a warning, and are no longer
  required. Failed logins share the limits of the web login, and `startScan`
  needs the admin role.
- With `auth.enabled: true`, the web UI has a login page and a first-run setup
  page that asks for the setup code from the server log. The new Account page
  changes your password, lists and signs out your sessions, and creates API
  tokens and app passwords, showing each secret once with a copy button. Admins
  get a Users page to add, rename, promote and delete accounts and to set new
  passwords. When a session ends, the UI returns to the login page and back to
  where you were after logging in. Plain users no longer see admin-only
  controls.
- `http.trusted_proxies` names reverse proxies whose `X-Forwarded-For` (the
  client IP) and `X-Forwarded-Proto` (HTTPS, for the cookie's `Secure` flag) are
  believed.

### Changed

- Building from source needs Go 1.27 or later.
- The container build files are now `deploy/Containerfile` and
  `deploy/Containerfile.release`, so they work with Podman as well as Docker.

### Fixed

- `lan_only` now also covers Slimproto: players, discovery requests and
  command-line clients (TCP and UDP 3483, TCP 9090) from addresses outside the
  local network are refused. Before, only the HTTP routes and SSDP were checked.

## [0.10.0] - 2026-11-11

### Added

- ReplayGain: the Settings page picks track, album or auto mode (album gain, or
  track gain while the queue is shuffled), a preamp, and whether to lower the
  gain so tagged peaks do not clip. Squeezelite players get the gain with each
  track and apply it as that track starts, so the level changes exactly at a
  gapless transition; the browser player applies it too. UPnP players play
  without it. Changes apply from the next track. Off by default.
- The device picker in the top bar can move playback to another player, keeping
  the position, as "Move playback here" on the Devices page does.

### Fixed

- The play button no longer flickers to a loading spinner when skipping tracks;
  the spinner now only shows when starting a track takes a moment.

## [0.9.0] - 2026-10-11

### Added

- Slimproto (Squeezebox protocol) player driver, on by default (turn it off with
  `--no-slimproto` or `slimproto.enabled: false`): turn on Squeezelite in the
  WiiM Home app (Device Settings) and pick musicd. musicd then decides when each
  next track starts on the WiiM, for gapless playback without relying on the
  renderer. Seeking in FLAC files is frame-accurate. Other Squeezebox-protocol
  players, such as squeezelite, work the same way. musicd remembers each such
  player's volume across restarts.
- A player reachable through both UPnP and Squeezelite, such as a WiiM, shows up
  once, under its own name. Squeezelite is used when it is on; the Devices page
  switches the protocol, moving a queue in progress along.
- While musicd restarts, and until the selected player has reconnected, the play
  button shows a spinner instead of play or pause, the other playback controls
  and shortcuts are disabled, and the progress bar stops and dims rather than
  guess. An open page reloads itself when musicd comes back as a different
  version (or asks to, while the browser itself is playing), so it does not keep
  running the old UI.
- A Squeezelite player keeps playing from its buffer while musicd restarts.
  musicd now picks that playback up when the player reconnects: the controls
  show it, and for FLAC the rest of the track follows from the exact frame the
  cut stream ended in, without a gap (other formats restart at the position,
  with a short gap), instead of stopping mid-song.
- The WiiM Home app now shows the title, artist, album and cover art of what
  musicd plays on a WiiM in Squeezelite mode. musicd answers the parts of the
  Squeezebox server interface the WiiM asks for (a command line on TCP 9090 and
  JSON-RPC on the HTTP port), which also lets the app find musicd in its server
  list. Its Next, Previous, pause, seek, repeat, shuffle and volume controls
  control musicd's queue, and switching the player off from an app pauses it.
  The app shows a new track up to about 5 s late, because the WiiM asks for it
  only every 5 s.

### Changed

- Previous pressed again within 5 seconds of restarting a track now goes to the
  previous track, and the 3 seconds after which Previous restarts a track count
  from when the player really restarted it.

### Fixed

- musicd could hang on shutdown when an SSDP announcement could not be sent, for
  example while macOS denies it Local Network access. Sending now gives up after
  2 seconds.
- Stopping musicd could still take several seconds: a player whose buffer is
  full stops reading, and its stream stayed blocked writing to it, and
  connections a browser opens ahead of time held the HTTP server for up to 5
  seconds. Shutdown now cuts both off at once.

## [0.8.0] - 2026-10-10

### Added

- Hovering the progress and volume bars shows where a click would land (the
  time, or the volume in percent), with a highlight up to the pointer and a
  handle at the current position.
- On phones, a More item in the bottom bar opens Genres, Folders, Playlists,
  Favourites, History, Queue, Devices and Settings, which were not all reachable
  there before.
- Ratings for artists (on the artist page) and tracks (on the now-playing page),
  as for albums. Artists in the REST API carry their `rating`.

### Fixed

- Stopping musicd took 10 seconds while a player was fetching a track; streams
  now end as soon as shutdown starts, so it stops at once.
- The now-playing page said "Playing on" while playback was paused or stopped;
  it now says "Playing", "Paused" or "Stopped", or names playback from another
  app.
- Very long album, artist and track titles took over the page; they now get a
  smaller font and are cut at three lines, with the full title on hover. The
  album's location stays on one short line, shortened with an ellipsis, and
  album and playlist covers line up with the top of the title.

## [0.7.0] - 2026-10-10

### Added

- The album page shows where the album's files are: the music folder and the
  album's folder or zip archive, linked to the folder browser, with the full
  path on hover and a button to copy it, plus the total size and number of
  files. Albums spread over several folders list them on request.
- "File info" in a track's menu shows its file name, full path (and zip
  archive), format, sample rate, bit depth, channels, bitrate, size,
  modification time, ReplayGain, genres, play count and MusicBrainz ID, with
  buttons to copy the file name, path and MusicBrainz ID. Hovering a track's
  title shows its file name. The now-playing page gets a ZIP badge for tracks
  played from a zip archive and a button to copy the track's full path.

## [0.6.0] - 2026-10-10

### Added

- Zip archives in the music folders are scanned like folders, so albums
  downloaded from Bandcamp can be played without unzipping them: tags, cover
  art, seeking and streaming to every player work straight from the archive,
  which is only read, never changed. Archives that were already extracted next
  to themselves are skipped, and compressed archives are reported as scan
  errors. Albums played from an archive have a ZIP badge in album lists and on
  the album page, and the folder browser shows archives with an archive icon.
  Playlist exports leave out tracks stored in archives, which other players
  cannot open, and say so.

### Fixed

- Reloading a folder page whose name contains a dot, such as "Mr. Bungle",
  showed "404 page not found" instead of the folder.

## [0.5.0] - 2026-10-10

### Added

- Favourites and history in the web UI: a heart on tracks, albums, artists and
  the now-playing screen, 1–5 star ratings for albums, a Favourites page, and a
  History page with the most played tracks and every play with its time and
  player. Home has "Most played" and "Favourite albums" shelves. Stars, ratings
  and plays are shared with Subsonic apps, and changes show up in open browsers
  right away. The REST API has `/starred`, `/history`, `/most-played/*` and star
  and rating endpoints.

### Fixed

- After a restart, when a WiiM had moved on to the next track by itself, the
  player bar showed the previous track's length and stopped at it. musicd now
  uses the scanned length.

## [0.4.0] - 2026-10-10

### Added

- OpenSubsonic API under `/rest`, so Subsonic apps such as Symfonium,
  Substreamer and Feishin can browse, search and stream the library, show cover
  art, sync it for offline use, manage playlists, and star, rate and scrobble
  songs, albums and artists. It is off by default; turn it on with
  `subsonic.enabled: true` and log in with `subsonic.username` and
  `subsonic.password`, or with `subsonic.api_key`. Files are streamed in their
  original format until transcoding exists.

## [0.3.0] - 2026-10-10

### Added

- Playlists: create, rename and delete playlists, add albums, artists, folders,
  playlists or tracks to them from the play menu ("Add to playlist…"), reorder
  by dragging, remove tracks, save the queue as a playlist, play or shuffle
  them, and export them as `.m3u8`. Playlist files (`.m3u`, `.m3u8`) in the
  music folders are imported read-only and kept in sync on rescans; album
  playlists written by rippers are skipped. Playlists also appear in the UPnP
  media server, so the WiiM Home app and VLC can browse and play them. The REST
  API has `/playlists` endpoints, and the queue accepts `playlistId`.

- When another app plays a track from musicd on a player (for example the WiiM
  Home app playing from musicd's MediaServer), the web UI shows that track and
  its progress, marked as playing from another app, and the Devices page names
  it. Play still takes the player back.

## [0.2.0] - 2026-10-10

### Added

- UPnP MediaServer: musicd announces itself on the network as a media server, so
  UPnP apps such as the WiiM Home app and VLC can browse the library by album,
  artist, album artist, genre, decade and folder, with recently added and
  recently played albums, search by title, artist or album, and play from it,
  with album art. Apps that subscribe to changes are told when a scan changes
  the library. It is on by default and can be turned off with
  `upnp.mediaserver: false`.

### Changed

- The album sort and filter controls are pill-shaped menus with icons, a
  checkmark on the current choice, keyboard navigation and typeahead. An active
  filter is highlighted and has a clear button.

### Fixed

- When another app started playing on a renderer whose musicd session was idle
  (for example the WiiM Home app playing from musicd's MediaServer), the web UI
  showed the session's own track with the other track's progress. The session
  now shows that another app took over the player, at the position where its own
  playback stopped. A saved position past the end of a track (left by this bug)
  is reset to 0:00 when musicd starts.
- After a restart, a renderer that had moved on to the next track by itself
  while musicd was down showed the previous track with a stuck progress bar.
  Sessions now keep their stream token, follow the renderer to the track it is
  playing, and resume a paused renderer in place instead of reloading it. The
  token is first saved by this version, so it takes effect from the next
  restart.
- A known renderer that missed the start-up search no longer stays offline for
  up to 5 minutes. musicd searches again after 10, 30 and 60 s while a
  previously seen renderer is missing, and logs a warning when a renderer
  answers but its description cannot be read.
- Artists, albums and genres whose tags differ only in Unicode normalization
  (for example "Dżem" with a precomposed or a decomposed "ż") are no longer
  listed twice. Tag values are stored in NFC, and the first scan after upgrading
  re-reads every file to merge existing duplicates.
- Artists and genres whose names differ only in the case of non-ASCII letters
  ("DŻEM" and "Dżem") or in spacing are merged. They are now matched on a
  normalized key instead of SQLite's ASCII-only `NOCASE` collation.

## [0.1.0] - 2026-10-09

### Added

- Architecture and planning documentation: README, architecture, protocols, data
  model, API, web UI, roadmap, development, licensing and contributing guides.
- MIT license.
- `musicd` binary with configuration from defaults, `config.yaml`, `MUSICD_*`
  environment variables and flags, structured logging, `/healthz` and graceful
  shutdown.
- Web UI scaffold (Vue 3, Vite, Tailwind CSS v4) embedded in the binary, with a
  fallback to `index.html` for client-side routes.
- Makefile, CI (lint, tests, web build, license checks, commitlint, changelog
  guard), goreleaser configuration for Linux and macOS on amd64 and arm64, and a
  Docker image.
- Library scanner for FLAC, MP3, M4A (AAC and ALAC), WAV, AIFF and Ogg (Vorbis,
  Opus and FLAC): tags, technical information, embedded and folder artwork,
  ReplayGain and MusicBrainz IDs. Rescans are incremental, and watched folders
  are rescanned within seconds of a change.
- Album grouping by MusicBrainz release, or by album artist and title, with
  multi-disc albums merged and compilations grouped under "Various Artists".
- Artwork service with resizing, a disk cache and a dominant accent colour per
  album.
- REST API for albums, artists, genres, tracks, folders, full-text search,
  home-screen shelves, library stats, scanning and settings, described in
  `api/openapi.yaml`.
- Streaming at `/stream/{id}` with Range and HEAD support, correct MIME types
  and DLNA headers.
- Server-side playback sessions per player with a queue, shuffle, repeat and
  play history. The queue and position survive a restart.
- WebSocket event stream with device, player, queue, scan and library events.
- "This browser" player: the web UI can play through its own audio element,
  driven by the server.
- Web UI: home shelves, a virtualized album grid with sorting and filters,
  album, artist, genre, folder and search views, a now-playing bar and view, a
  drag-to-reorder queue, devices, settings (music folders, rescan, theme),
  keyboard shortcuts and a mobile layout.
- UPnP control point: SSDP discovery of MediaRenderers, AVTransport and
  RenderingControl control, GENA event subscriptions with polling as a fallback,
  and DIDL-Lite metadata with album art.
- Gapless playback on renderers that support `SetNextAVTransportURI`, with an
  automatic fallback for those that don't.
- The session detaches when another app or input takes over a renderer, and
  resumes on play.
- Devices page: rename players, see their status, and transfer playback between
  players.
- LinkPlay (WiiM) helper for device information, volume fallback and input
  detection.
- `advertise_address` auto-detection, with per-renderer subnet matching.
- `upnp.renderers` setting for renderers on networks where multicast is blocked.
- `fakerenderer` development tool that simulates a UPnP renderer, with a `-lag`
  option that mimics renderers that apply commands late.

### Fixed

- Play/pause, the progress bar and the volume slider no longer flicker or jump
  back after a click while a UPnP renderer is still catching up, and the
  progress bar no longer stutters because renderers report positions in whole
  seconds.
- "Move playback here" (formerly "Transfer here") on the Devices page now moves
  whatever is playing, even after the device picker was already switched to the
  target. It always starts playback on the target player.
- Moving playback to a UPnP renderer, and resuming after a restart, keep the
  current position instead of starting the track from the beginning. The seek is
  now sent once the renderer has started playing, because renderers reject or
  ignore it while still buffering.
- The start of the track is no longer heard briefly when playback resumes at a
  position. The browser player starts at the position directly. UPnP renderers
  are first asked to seek before playing, and otherwise stay muted until the
  seek has happened.
- Moving playback to a UPnP renderer no longer sometimes skips to the next
  track. Renderers can report the previous item's duration and a brief STOPPED
  while seeking, which looked like the end of the track. musicd now trusts the
  scanned duration and ignores state blips during seeks.
- Commands to UPnP renderers no longer fail with `EOF` when a device closes an
  idle connection: each request uses a fresh connection and is retried once if
  the connection drops.
- "Move playback here" no longer offers to move a player's music onto itself,
  ignores paused sessions left over from closed browser tabs, and works when two
  players are playing different music (the target's queue is replaced).
- The web UI no longer loses track of a WiiM that is playing musicd's queue. The
  WiiM reports the placeholder `THIRD-DLNA` instead of the track URI, which
  musicd mistook for another app taking over. Stream URLs are now compared by
  track, session and sequence number, and non-URI values are ignored.
- The progress bar no longer jumps to 100% and back to 0% when a new track
  starts. A renderer's position from the previous track is no longer applied to
  the new one.
- Pausing no longer pulls the progress bar back slightly before it stops.
- Moving playback to a WiiM no longer shows the progress bar at 0:00 or 100 %,
  or the play button, while the WiiM starts. The UI switches to the target
  player immediately and shows it loading at the current position.
- Moving playback to a WiiM that was paused on a stream from an earlier musicd
  run no longer starts the track from the beginning and stays silent for 15
  seconds.
- On a WiiM, the progress bar no longer jumps to the previous track's position
  when skipping to the next track, and no longer moves when pausing (including a
  first pause report with an outdated position, a late report that the WiiM is
  still playing, and pausing from the WiiM's own app), or when pressing play
  after seeking while paused.
- Seeking while paused on a WiiM no longer plays a moment of audio, and play
  then starts at the sought position instead of the old one: the WiiM starts
  playing when it seeks, so the seek is kept until Play and performed once the
  WiiM is playing, muted until then. This also works right after musicd
  restarts, when the progress bar used to jump back to the WiiM's old position.
  When the WiiM lands a little before the sought position, or takes a moment to
  start moving after a seek or resume, the progress bar now waits for it instead
  of stepping back. After a seek or resume, the progress bar waits for the
  WiiM's actual position, which can be a second or two off the target.
- Pressing play after Spotify (or another app) took over a WiiM now takes it
  back: the UI no longer stays on "another app took over this player" while
  musicd's music plays.
- When Spotify (or another app) takes over a WiiM, the progress bar no longer
  jumps to the end of the track: it stays where playback stopped, and pressing
  play resumes from there.
- Stopping a WiiM mid-track from another app no longer skips to the next track.
  The WiiM reports the full track duration as its position when stopped, which
  looked like the end of the track.

### Changed

- The play/pause button shows a spinner while a player loads, including while
  playback moves to another player, until the player confirms it is playing at
  the right position.
- `log.level` accepts `trace`, which logs every status report from the players.
- `fakerenderer -wiim` mimics quirks seen on a WiiM Pro Plus.

[Unreleased]: https://github.com/brassy/brassy/compare/v0.17.1...master
[0.17.1]: https://github.com/brassy/brassy/compare/v0.17.0...v0.17.1
[0.17.0]: https://github.com/brassy/brassy/compare/v0.16.0...v0.17.0
[0.16.0]: https://github.com/brassy/brassy/compare/v0.15.0...v0.16.0
[0.15.0]: https://github.com/brassy/brassy/compare/v0.14.0...v0.15.0
[0.14.0]: https://github.com/brassy/brassy/compare/v0.13.0...v0.14.0
[0.13.0]: https://github.com/brassy/brassy/compare/v0.12.0...v0.13.0
[0.12.0]: https://github.com/brassy/brassy/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/brassy/brassy/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/brassy/brassy/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/brassy/brassy/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/brassy/brassy/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/brassy/brassy/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/brassy/brassy/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/brassy/brassy/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/brassy/brassy/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/brassy/brassy/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/brassy/brassy/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/brassy/brassy/releases/tag/v0.1.0
