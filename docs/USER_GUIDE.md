# User guide

How to install Brassy, point it at your music and play it on a WiiM, in a
browser or from a phone app. If something doesn't work, see
[TROUBLESHOOTING.md](TROUBLESHOOTING.md).

## Install

Brassy is one binary for macOS and Linux (amd64 and arm64). Pick one of these:

- **Homebrew:**

  ```sh
  brew tap tallica/tap
  brew trust --tap tallica/tap
  brew install tallica/tap/brassyd
  ```

- **Release archive:** download `brassyd_<version>_<os>_<arch>.tar.gz` from the
  GitHub releases page and put `brassyd` somewhere on your `PATH`, such as
  `/usr/local/bin`. The archive also holds a sample config and the service files
  described in [Run it as a service](#run-it-as-a-service).
- **Container:** `ghcr.io/brassy/brassyd`, run on the host network:

  ```sh
  docker run -d --name brassyd --network host \
    -v /path/to/music:/music:ro -v brassyd:/data ghcr.io/brassy/brassyd
  ```

  `deploy/compose.yaml` does the same with Docker Compose or Podman Compose.

- **From source:** `make build` (needs Go and pnpm), which writes `bin/brassyd`.

Brassy must run on the same network as your players, because it finds them, and
they find it, with multicast and broadcast. That is why the container needs
`--network host`.

## First run

```sh
brassyd --music /path/to/music
```

Then open `http://<server-ip>:8080` in a browser (`http://localhost:8080` on the
same machine). Brassy scans the folder, which takes a few seconds for 10,000
tracks, and fills in the library as it goes. On macOS, allow "Local Network"
access when asked; without it Brassy cannot see your players
([details](TROUBLESHOOTING.md#macos-local-network-permission)).

Everything Brassy writes goes to its data directory:
`~/Library/Application Support/brassyd` on macOS, `~/.local/share/brassyd` on
Linux (or `$XDG_DATA_HOME/brassyd`), and `/data` in the container. Your music
folders are only ever read: tags, artwork and playlists are never written back.

## Music folders

- **Adding folders:** pass `--music` once per folder, list them under
  `music_dirs` in the config file, or add them on the **Settings** page (admins
  only, when logins are on). Folders added in Settings are remembered in the
  database.
- **What is scanned:** FLAC, MP3, AAC/ALAC (`.m4a`, `.m4b`, `.mp4`), Ogg
  (`.ogg`, `.oga`), Opus, WAV and AIFF (`.aiff`, `.aif`, `.aifc`) files, their
  tags and embedded or folder artwork (`cover.jpg`, `folder.png` and the like).
  Zip archives, such as Bandcamp downloads, are scanned like folders and played
  straight from the archive. `.m3u` and `.m3u8` files become read-only
  playlists. Cover images over 64 megapixels are skipped.
- **The same album in several formats** shows once, in the best one: lossless
  before lossy, then the highest quality. The other files stay in **Folders**,
  where you can play them.
- **Keeping up to date:** Brassy watches the folders and picks up changes within
  seconds. Network shares often don't report changes, so there is also a full
  rescan every 6 hours (`scan.interval`), and **Rescan** in Settings starts one
  at once.
- **Switching a folder off:** the switch next to a folder in Settings hides its
  tracks from every client without forgetting their stars, play counts and
  playlist entries. Switching it on brings them back.
- **A folder inside another one**, such as a drive mounted in your music folder,
  can be added as its own music folder. Switching it off or unplugging it then
  leaves the outer folder as it is.
- **A folder that goes missing**, such as an unplugged drive or an unmounted
  share, keeps its tracks and imported playlists and shows "Not found" in
  Settings. Within about 30 seconds of coming back, it is scanned and watched
  again.

Album grouping, compilations and multi-artist tags follow the rules in
[DATA_MODEL.md](DATA_MODEL.md). Tips for fixing FLAC tags are in
[FLAC_TIPS.md](FLAC_TIPS.md).

## Play music

The queue lives in Brassy, not in the player. You choose a player in the
**device menu** at the top of the web UI, then play an album, a playlist or a
track. The **Devices** page lists every player found, and **Move playback here**
moves what is playing to another player.

### In the browser

Choose **This browser** in the device menu. The browser plays the original
files, so it needs to support their format (FLAC works in current Chrome,
Firefox and Safari). The browser's media keys and media controls pause and
resume it, and skip tracks and seek through the server (to verify in Chrome and
Safari).

### Desktop app (macOS)

The desktop app, for macOS 13 or later, shows the web UI in its own window and
plays through a player built into the app. Releases carry it as
`brassy_<version>_macos_arm64.zip`, for Apple silicon: unzip it and move
`Brassy.app` to Applications. Or, with the tap from [Install](#install) added,
run `brew install --cask tallica/tap/brassy`. The app isn't notarized, so macOS
blocks its first start; right-click it and choose **Open**, or run
`xattr -d com.apple.quarantine /Applications/Brassy.app`.

To build it yourself, run `make desktop-app` and open `bin/Brassy.app`. What it
needs is in [DEVELOPMENT.md](DEVELOPMENT.md#prerequisites).

On first start, the app finds Brassy on the network by itself. If it finds none,
or the saved server doesn't answer, the window says so and tries again, after
10, then 20, then 30 seconds (and every 30 seconds after that). You can also
type the server's address there (`<server-ip>`, or `http://<server-ip>:8080` if
the server doesn't answer discovery) or search the network again. **Use Spotify
only** opens the app without the server: Spotify, its queue, search and settings
work, the library and Brassy's players don't, and the top bar links back to that
page. The app keeps looking for the server meanwhile, every 15 seconds for five
tries, and opens the whole UI once it answers; after that, retry from the
connect page. The app remembers the server it connects to. You can also name it
at start with `open /Applications/Brassy.app --args -server <server-ip>`, adding
`-http http://<server-ip>:8080` as above. `-name` sets the player's name and
`-debug` logs at debug level. Its player is listed as **This computer** in the
device menu and is the one selected. Brassy sends it audio over Slimproto, so
the app needs the server's port 3483 and works within your network only.
Settings are kept in `~/Library/Application Support/Brassy/config.json`. Only
one copy of the app runs at a time: a second one says in its window that the app
is already running. The window's page is served on port 47800; if another
program uses it, the app says so, and `-port` picks another.

The menu bar has **Settings…** (`⌘,`), the main pages under **Go** (`⌘1` to
`⌘8`), play, pause and skip under **Playback**, and links to these docs under
**Help**. **About Brassy** shows the app's version.

Heard on a Mac, through the built-in player:

- Gapless: the next track follows with no gap.
- FLAC and MP3 play, hi-res FLAC (24-bit, 96 kHz and up) included.
- WAV, AIFF and Ogg Vorbis play, and seeking in them lands where you click.
- AAC and ALAC in `.m4a` files play gaplessly, and seeking in them lands where
  you click.

The media keys, headphone buttons and the macOS Now Playing widget in the menu
bar or Control Center act on what the player bar shows: Brassy on the selected
player, a WiiM included, or Spotify. F8 and next and previous were heard with
the window in front. What the widget shows (title, artist, album, cover and
position), its progress bar seeking, which keys reach the app while its window
is hidden or minimised, how AirPods and wired headsets behave, and the controls
on a WiiM or Spotify are to verify.

Opus and the server's ReplayGain, applied per track on top of the volume, are to
verify. Raw AAC (`.aac`) files are not added to the library, so they play
nowhere yet; use M4A.

Limits of this first version:

- macOS 13 or later only.
- The app is not signed or notarised yet.

#### Spotify

The app can make this Mac a Spotify Connect speaker by running Spotify Soloist,
Spotify's own Connect receiver, or connect to a Soloist you run elsewhere, such
as on a Raspberry Pi with a DAC. Soloist's sound plays on the machine it runs
on, not on Brassy's players; a WiiM is a Spotify Connect speaker of its own.
Soloist is not part of the app: download it yourself from
[Spotify](https://github.com/spotify/soloist). Running it on this Mac needs
Apple Silicon and Soloist 2.0.0.1 or newer: the app gives it the API key with
`setup-api-key`, which older builds lack.

1. In the
   [Spotify developer dashboard](https://developer.spotify.com/dashboard), get a
   Soloist API key.
2. In the app's Spotify settings, choose **Run Soloist on this Mac**, with the
   path of the binary and the key, or **Connect to a running Soloist**, with its
   address as `host:port`. The Spotify app lists a Soloist run on this Mac as
   "Brassy" unless you give it another name; Brassy.app itself shows it as "This
   computer" until then.
3. In the Spotify app, pick that device from the list of devices to play on.
   Soloist remembers the account from then on.

Soloist builds expire 90 days after they are built. Then download a new one;
saving the settings again starts it, also when it replaced the old one at the
same path.

To run Soloist yourself, start it with `--ws <address>:<port>` so the app can
reach it, for example `--ws 127.0.0.1:9000` on this Mac. Soloist's WebSocket has
no password: on an address other than loopback, anyone on your network can
control it. The app keeps these settings in
`~/Library/Application Support/Brassy/spotify.json`, readable by your user only.
The API key in it is sealed with a key tied to this Mac, so a copy of the file,
in a backup or a bug report, doesn't reveal it. This doesn't protect it from
programs running as you on this Mac. On another Mac, such as after restoring a
backup, enter the API key again.

The app can also connect your Spotify account, to show and control what plays on
it. It signs in with a Spotify developer app of your own, since Spotify gives no
shared one to apps like this:

1. In the
   [Spotify developer dashboard](https://developer.spotify.com/dashboard),
   create an app with the Web API. As its redirect URI, add the one the app's
   Spotify settings show, such as
   `http://127.0.0.1:47800/desktop/spotify/callback`. It has the app's port in
   it, so add another if you change the port.
2. Paste the app's client ID into the app's Spotify settings, then choose
   **Connect** and sign in to Spotify. You come back to Settings once it's done.

Signing in asks Spotify to let the app see and control your playback, and to
read your playlists, Liked Songs and recently played tracks, so the Spotify page
can list their tracks and show what played last. A sign-in made before the app
asked for the last three stays connected. Until you allow them, Spotify settings
and the Spotify page say "Spotify needs your permission" with an **Allow
access** button, which opens Spotify's consent page and comes back to Settings.

A developer app starts in Development Mode: at most 5 Spotify users, each added
to its allowlist in the dashboard, can sign in with it, and its owner needs
Spotify Premium. Spotify ends a sign-in after 6 months; then choose **Connect**
again. **Disconnect** forgets the sign-in, and so does changing the client ID.
The sign-in is kept in `spotify.json` too, sealed to this Mac as the API key is:
on another Mac, choose **Connect** again.

The app's **Spotify** page, in the sidebar (under **More** on a narrow window),
shows what plays on your account, on any device such as the WiiM, with a link to
open it in Spotify; the controls are in the player bar. Without a connected
account, the page shows what plays on Soloist. When nothing plays on your
account and Soloist still holds a paused track, the page shows that track; pick
Soloist in the output picker to show it in the player bar, whose **Play**
resumes it on Soloist (to verify).

While a track plays from an album, a playlist, Liked Songs or an artist, the
page shows that album or list: its cover, name and track count, then its tracks,
with the playing one marked. Click a track, or press Enter on it, to play it
there, on whatever device plays (not in an artist's list); on a device that
takes no commands from other apps, the list is only shown. Without a connected
account, the page for Soloist shows the playing track under the album or
playlist's name, when Soloist sends it. The page lists up to 500 tracks and says
how many more are in Spotify. Spotify gives apps the tracks of albums, of your
own and collaborative playlists and of Liked Songs. For other people's playlists
and Spotify's own (such as Discover Weekly), the page shows only the playing
track, unless "Spotify's own mixes (experimental)" is on (see **Made for you**
below). With it on, an artist's page also lists the artist's popular tracks,
where a click plays the list from that track on, and below the albums its
playlists, playlists featuring it and **Fans also like**. Without it, for an
artist's popular tracks, played from the artist's page on Soloist, it lists the
tracks Soloist has played and queued from them, in the list's order; they only
show, since Spotify can't start an artist's list at a track (to verify), and
tracks from before you opened the page are missing. Played from another device,
an artist shows only the playing track. With a connected account, an artist that
plays also lists its albums below, as when you open it. Anything else, such as a
podcast, shows the playing track on its own.

When nothing plays on your account and Soloist holds no track, the page shows
"Nothing playing" without a connected account. With one, it shows your home:
**Recently played** (the last song, then the last song of each album, playlist,
artist or Liked Songs before it), **Your playlists**, **Saved albums** and **Top
artists**. An album or a recently played song names its artists: click a name to
open that artist. Click a card to open it as you would a search result, or hover
it and press **Play** to start it; **Show more** adds more playlists and albums.
**Made for you** lists your Daily Mixes and the like once you turn on "Spotify's
own mixes (experimental)" in **Settings → Spotify (this app)** and sign in there
with the code it shows. The same switch lists the tracks of playlists you don't
own and fills in artists' pages. It uses an API Spotify keeps for its own apps:
it can stop working at any time, and Spotify may restrict an account that uses
it (see [LICENSING.md](LICENSING.md#8-spotifys-private-api)). With the switch
off, the row shows only playlists Spotify shares with apps, usually none (to
verify). A row that needs a new sign-in shows "Spotify needs your permission"
with **Allow access**, and one that fails shows its error, while the others
stay. A section Spotify sends nothing for is left out.

With a connected account, the web UI's own Home page also shows **Recently
played** and **Your playlists** under the Spotify logo (not the ones Spotify
owns) after the library's shelves, 20 cards each, even when the library is
empty. A card opens on the Spotify page, and **Back** there returns to the
Spotify home; hover it and press **Play** to start it. A shelf that fails shows
its error and leaves the others.

On the Spotify page, the sidebar lists its sections under **Spotify**: **Home**,
**Playlists**, **Liked Songs**, **Albums**, **Artists** (your top artists, then
the artists you follow) and **Podcasts** (your saved shows). Each is a full page
with its own address, so Back and reload return to it; on a narrow window the
sections are tabs at the top of the page. Choosing a section closes anything
opened, and the home button beside an opened album or artist goes back to
**Home**.

Click a show in **Podcasts** to see its episodes, newest first. Click an episode
to play it on its own, or **Play** to play the newest; the heart saves the show
to your library or removes it. An episode's "…" menu adds it to the queue or to
a playlist. Whether Spotify accepts these calls for your account is to verify.

With a connected account, the search box at the top of every page searches your
library and Spotify. The search page shows the library's results first, then
Spotify's under **Spotify**. The **All**, **Library** and **Spotify** buttons
above the results pick where to search, and so does starting the search with
`spotify:` (or `sp:`) for Spotify alone or `lib:` (or `library:`) for the
library alone: the prefix leaves the box and the matching button is chosen. A
pasted Spotify link such as `spotify:album:…` is searched as it is. Focus the
empty box to see your recent searches, each with where it searched; a search is
remembered when you press Enter or use one of its results. Without Spotify, in a
browser or with no connected account, the box searches the library alone, as
before.

Spotify shows up to 10 songs, albums and artists, and **Show more** under a
section adds more of them. Click a song, or press Enter on it, to play it on its
own: where your account plays, or, with nothing playing, on the device marked
"Starts here". With no device to start on, or while your account plays on a
device that takes no commands from other apps, songs are only shown.

An album or artist opens on the Spotify page. Click an album to see its tracks:
click a track to play it within the album, or **Play** to play the album from
its start. Click an artist to see its albums and, below them, its singles and
EPs, its compilations and the releases it appears on, and click one to open it;
**Play** plays the artist, and Spotify picks what it starts with. An artist
shows albums, not tracks, because Spotify no longer lets apps list an artist's
tracks. An album or artist that already plays has no **Play**: while paused it
shows **Resume**, which continues it where it stopped, and the player bar pauses
it. **Back** returns to the search results, and the home button to the Spotify
home.

An opened album or artist takes the place of what plays on the Spotify page; the
song that plays is marked in the results and the album. Click the track in the
player bar to see what plays again.

Spotify's devices are outputs, like Brassy's players: the **Devices** page lists
them under **Spotify Connect**, below Brassy's **Players**, and so does the
output picker. **Use** on a Spotify device moves the playback there and shows
Spotify in the player bar. Playing music keeps playing; Spotify won't move
paused playback, so a paused track is shown as paused on that device and
**Play** resumes it there, as for the Soloist's track below. Greyed-out devices
don't take commands from other apps. With nothing playing on Spotify, there is
no playback to move: the device Spotify starts on is marked "Starts here",
Soloist (this computer) by default. When the Soloist holds a paused track,
**Use** on another device moves that track there, shown in the player bar as
paused on that device, and **Play** resumes it there from where it stopped (a
podcast episode only when it was playing from its show or a playlist; from a
show, to verify); only Play and seeking work until then. Otherwise **Use** on
another device makes it the one Spotify starts on, without playing anything,
until the app reloads. The Soloist's row says what it is doing, such as "Ready";
a **Soloist** notice appears there only when something needs doing, such as
picking it in the Spotify app or downloading a new build.

While Spotify plays, the player bar at the bottom of every page shows and
controls it instead of Brassy's player, and so do the keyboard shortcuts; it
goes back to Brassy once a Brassy player starts playing. Its track links to the
Spotify page. On a Soloist the app runs, the bar shows the stream's quality,
such as `FLAC 44.1` with Spotify's Lossless quality or `OGG 160k` without;
Spotify reports no quality for other devices. Each device's quality, Lossless
included, is set in the Spotify app's device menu; the app can't set it, because
neither Spotify's Web API nor Soloist offers a way to. Starting Brassy from the
app, or moving its playback to another player, pauses Spotify (not on a device
that takes no commands), and playing Spotify from the bar pauses Brassy; starts
made elsewhere, such as from your phone, pause nothing. The output picker at the
top lists your Spotify Connect devices under **Spotify**, below Brassy's
players, and marks the one choice the bar and the shortcuts control. Picking a
Brassy player hands the bar to Brassy. Picking the device Spotify plays on hands
the bar to Spotify; picking another one moves Spotify's playback there, playing
or paused as it was, and hands the bar to Spotify; if Spotify plays, Brassy
pauses. Picking never starts playback. The next start takes the bar again. While
the bar shows Spotify, Brassy's selected player reads "Brassy plays here": a
start from the library plays there, and a toast names the player when it starts.
While the bar shows Spotify, the queue page (and the bar's queue button) lists
what plays next on Spotify, read-only; Brassy's queue shows again when the bar
goes back to Brassy.

The steps above were followed with Soloist 2.0.0.1 on macOS and a real Spotify
account. A later Soloist release may change what the app reads from its log,
such as the quality badge.

### On a WiiM over UPnP

Nothing to set up: the WiiM shows in the device menu within a few seconds of
Brassy starting. Brassy sends it the original file bytes, gapless when the WiiM
supports it, and the WiiM Home app shows the track and its cover. Starting
Spotify or another source on the WiiM takes it over; playing from Brassy again
takes it back.

### On a WiiM in Squeezelite mode

A WiiM with the Squeezelite client can also play through Brassy as a Squeezebox
player. In the WiiM Home app, open the device's settings, turn on
**Squeezelite** and pick your Brassy server from the list. The WiiM then appears
in the device menu, and its buttons, volume and the WiiM Home app control
Brassy's queue. Brassy also applies ReplayGain in this mode, which it can't do
over UPnP.

A WiiM that is reachable both ways shows once on the Devices page, with a
**Protocol** switch.

### Browsing from the WiiM Home app or VLC

Brassy is also a UPnP media server. The WiiM Home app (under its media server
list) and VLC (under Local Network or UPnP) find it by its server name
(`server_name`, "Brassy" by default) and can browse and play from it. In that
case the app holds the queue, not Brassy.

## Phone and desktop apps (OpenSubsonic)

Apps such as Substreamer (tested), Symfonium and Feishin (both to verify) talk
to Brassy's OpenSubsonic API, which is off by default.

1. Set `subsonic.enabled: true` (or `BRASSY_SUBSONIC__ENABLED=true`).
2. With logins off, also set `subsonic.username` and `subsonic.password`, which
   the app then uses. With logins on, create an **app password** on the Account
   page instead, and log in with your username and that app password.
3. In the app, the server address is `http://<server-ip>:8080`.

Stars, ratings, plays and playlists are shared between the web UI, the apps and
every account. An app can browse one music folder at a time if it offers a
folder picker. Details are in
[PROTOCOLS.md](PROTOCOLS.md#3-opensubsonic-api-milestone-m7).

## ListenBrainz

Brassy can send what you play to [ListenBrainz](https://listenbrainz.org). Copy
your user token from
[listenbrainz.org/settings](https://listenbrainz.org/settings/), paste it under
**Settings → ListenBrainz** and choose **Connect** (admins only). From then on,
every play is sent: from the WiiM, other players, the browser, and Subsonic apps
that report plays. A play counts at half the track or 4 minutes, whichever comes
first. Plays made before you connect are not sent, and neither are plays made
between **Disconnect** and connecting again. Sending to a real ListenBrainz
account is still to verify.

Plays are sent within about 30 seconds. If ListenBrainz or the internet can't be
reached, they wait and go later, in order. If ListenBrainz stops accepting the
token, Settings says so, and the plays wait until you connect again with a new
token for the same user, and are then sent. Brassy sends to one ListenBrainz
user: plays from every account and player go there.

Subsonic apps that send plays to ListenBrainz themselves count them twice, so
turn that off in the app. This is the only feature that makes Brassy connect to
the internet, and only after you connect it.

## Logins

Logins are off by default, which suits a home network where everyone may use
everything. To give each person an account, or keep guests out of Settings, turn
on `auth.enabled`. Players keep working without a login. The steps, including
the setup code and password resets, are in [AUTH.md](AUTH.md#turning-logins-on).

## Configuration

Settings come from, in rising order: defaults, a config file
(`--config /path/to/config.yaml`), `BRASSY_*` environment variables, and
command-line flags. Every setting is listed with its default in
[`deploy/config.example.yaml`](../deploy/config.example.yaml), and the flags in
[DEVELOPMENT.md](DEVELOPMENT.md#sample-config). The ones you are most likely to
need:

| Setting             | Flag          | Use                                                                                                                                    |
| ------------------- | ------------- | -------------------------------------------------------------------------------------------------------------------------------------- |
| `music_dirs`        | `--music`     | Your music folders                                                                                                                     |
| `server_name`       | `--name`      | The name players and apps show                                                                                                         |
| `http.listen`       | `--listen`    | Another port than `:8080`                                                                                                              |
| `advertise_address` | `--advertise` | The address players use to reach Brassy, if it picks the wrong network ([details](TROUBLESHOOTING.md#players-are-found-but-dont-play)) |
| `upnp.renderers`    |               | Players to add by URL when discovery is blocked                                                                                        |
| `auth.enabled`      |               | Logins                                                                                                                                 |
| `subsonic.enabled`  |               | The OpenSubsonic API for apps                                                                                                          |
| `scan.on_start`     |               | Scan the library when Brassy starts (default on)                                                                                       |
| `playback.restore`  |               | Reload each player's queue, paused, when Brassy starts (default on)                                                                    |

An environment variable is `BRASSY_` plus the key in capitals, with nested keys
joined by `__`: `BRASSY_DATA_DIR=/data`, `BRASSY_AUTH__ENABLED=true`. List
settings (`music_dirs`, `scan.artist_separators`, `upnp.renderers`,
`http.trusted_proxies`) take comma-separated values, as in
`BRASSY_MUSIC_DIRS=/music,/more-music`. The container image sets
`BRASSY_DATA_DIR=/data` and `BRASSY_MUSIC_DIRS=/music`.

## Run it as a service

Installed with Homebrew, `brew services start brassyd` starts Brassy now and at
login.

The release archive includes a systemd unit for Linux
(`deploy/brassyd.service`), a launchd agent for macOS
(`deploy/io.github.brassy.brassyd.plist`) and a Compose file. Each one has its
install steps in a comment at the top, and
[DEVELOPMENT.md](DEVELOPMENT.md#running-on-a-server) summarises them.
`brassyd -healthcheck` exits 0 when the server answers, for use in monitoring.

## Back up and upgrade

Back up the whole data directory with Brassy stopped. It holds the database
(`brassy.db`, with your stars, play history, playlists, queues and accounts),
`secret.key` and the artwork cache. Keep `secret.key` with the database
([why](AUTH.md#opensubsonic)). The database also holds your ListenBrainz token,
so keep backups private.

To upgrade, replace the binary or pull the new image and restart; with Homebrew,
run `brew upgrade brassyd` and `brew services restart brassyd`. Brassy updates
the database schema on start. Check [CHANGELOG.md](../CHANGELOG.md) first for
anything that changed.
