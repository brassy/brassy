# Web UI

## Stack

- **Vue 3** (Composition API, `<script setup>`, TypeScript)
- **Vite+** (`vite-plus`, the `vp` CLI): Vite for the dev server and build,
  Vitest for tests, Oxlint and Oxfmt for `vp check`. All of it is configured in
  `web/vite.config.ts`
- **Tailwind CSS v4** (via the `@tailwindcss/vite` plugin), with dark mode as
  the default and a light theme option
- **Pinia** for state, **Vue Router** for routing
- **@tanstack/vue-query** for server-state caching (invalidated by
  `library.changed`)
- **openapi-typescript** generates types from `api/openapi.yaml`
- Icons from `@lucide/vue` (ISC). Virtual scrolling with `@tanstack/vue-virtual`
  (MIT), for big lists
- Tests: **Vitest** (via `vp test`, imported from `vite-plus/test`) with
  `@vue/test-utils` and happy-dom. `vue-tsc` type-checks the single-file
  components

The build output goes to `web/dist/app`, which is embedded in the Go binary with
`//go:embed all:dist` (`web/dist/.gitkeep` keeps the embed pattern valid before
the first build). In development, Vite proxies `/api`, `/art`, `/stream` and
`/healthz` to the backend: `localhost:8080`, or the URL in `BRASSY_URL`.

## Layout

```
┌───────────────────────────────────────────────────────────────────────┐
│ ☰ ‹ › Search…                                [🔊 WiiM Pro ▾]  ⚙       │  top bar + device picker
├──────────┬────────────────────────────────────────────────────────────┤
│ Home     │                                                            │
│ Albums   │                 main view (router-view)                    │
│ Artists  │                                                            │
│ Genres   │                                                            │
│ Folders  │                                                            │
│ Playlists│                                                            │
│ Favourit…│                                                            │
│ History  │                                                            │
├──────────┴────────────────────────────────────────────────────────────┤
│ ▣ Title — Artist · FLAC 24/96     ⏮ ⏯ ⏭   ━━━━●──── 2:13/4:12   🔈━━ ☰ │  now-playing bar
└───────────────────────────────────────────────────────────────────────┘
```

The top bar's ‹ and › (`HistoryButtons`) step back and forward through the pages
visited, as the desktop app has no browser toolbar; each is disabled with
nowhere to go (the router's history state has no `back` or `forward`). On
`/spotify` with an album or artist opened there, which changes no URL, ‹ closes
it first, as the page's own Back does.

The top bar's search box (`#global-search`, focused by `/`) goes to `/search` as
it is typed. In the desktop app with a connected Spotify account it searches the
library and Spotify: a prefix at the start of the text (`spotify:` or `sp:` for
Spotify, `lib:` or `library:` for the library, any case; `lib/searchScope.ts`)
leaves the box and sets the URL's `in`, a bare prefix goes to `/search?in=…`,
and a Spotify URI (`spotify:album:…`) stays a term. Every navigation from the
box carries `in`; typing from a page other than `/search` starts at All. The box
takes at most 200 characters there, and the search page cuts the term it sends
Spotify to 200 bytes of UTF-8 (`cutToBytes`), as the app's Spotify search
answers 400 above that. Focused while empty, it lists the recent searches below
it (`useRecentSearches`: a combobox with a listbox, an X per search and "Clear
recent searches"; picked with a click or ArrowDown and Enter, closed by Escape,
typing or blur): a search is saved with its scope's prefix (`withScope`) on
Enter, or when one of its results is used (never by the debounced typing alone),
newest first, once whatever its case, at most 8, per browser in localStorage
`brassy.recentSearches`; picking one restores its scope and searches it at once.
In a browser, or with no connected account, the box is the library's alone: no
prefix is read, no recent searches, no length limit.

The now-playing bar controls the player picked in the top bar. In the desktop
app it follows Spotify instead while Spotify is what most recently started
playing, on any page: the track links to the Spotify page, the subtitle names
the Spotify device, and the speaker button mutes by setting Spotify's volume to
0 and unmutes back to the last level heard (50 if none is known), since Spotify
has no mute command. The format badge shows only for a Soloist the app launched,
such as `FLAC 44.1` or `OGG 160k`, read from its log
([PROTOCOLS.md](PROTOCOLS.md) §5); other Spotify devices show none. A paused
source stays in the bar until the other starts; Brassy wins when both play at
load, and a Brassy player another app took over (detached) doesn't count as
playing. On a Spotify device that takes no commands (restricted, such as a car),
the controls are disabled and the subtitle says so; the volume is disabled on
one that can't set it. Starting Brassy from the app, a move of its playback to
another player included, pauses Spotify if it plays, except on a device that
takes no commands, and playing Spotify from the bar pauses the selected Brassy
player; starts made elsewhere (a phone, a player's buttons) pause nothing. A
start that takes the bar from Spotify, other than a move, toasts the player
Brassy plays on. In the desktop app with a Spotify account connected, the top
bar's output picker adds a Spotify section with the account's Connect devices (a
restricted one disabled, unless Spotify plays on it). The device Spotify plays
on always has a row, even while the list is loading or lags behind the playback.
The picker marks a single choice, the bar's source: Brassy's selected player, or
the Spotify device that plays, and its button names that device. Picking a
Brassy player selects it and hands the bar to Brassy. Picking the device Spotify
plays on only hands the bar to Spotify; picking another one transfers playback
there, playing if Spotify played and paused if it was paused (picking never
starts anything, as for a Brassy player), pauses Brassy if Spotify plays and
hands the bar to Spotify, and a failed transfer changes neither. With no Spotify
playback there is nothing to move: the Spotify section marks the start device
instead ("Starts here"), the store's `startDevice`: the Soloist, unless another
device was picked since the app loaded (held in memory only), never a restricted
one. Picking another unrestricted device makes it the start device and sends
nothing; a play in a context with no account playback is sent there. While the
page follows a Soloist that holds a paused track, its row reads "Paused" and
picking it also hands the bar to Spotify. Starts and moves of Brassy pause
Spotify only once they succeeded, and a failed move gives the bar back. The
choice holds until the next start, which takes the bar as before. While the bar
shows Spotify, Brassy's selected player carries the note "Brassy plays here"
instead of a mark, since a Brassy start plays there. A Spotify device whose name
still comes through as a bare id (32 or more hex digits) shows as a label from
its type, such as "Receiver", or "Spotify device" for an unknown type, wherever
its name appears; the id stays in a tooltip (not in the bar's subtitle), and the
row's note leaves out the type the label already says.

On mobile (under 768 px), the sidebar becomes a bottom tab bar (Home, Albums,
Artists, Search and More, which opens a panel with the other sections, Devices
and Settings), and the now-playing bar expands into a full-screen player.

## Views and routes

| Route                           | View           | Notes                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| ------------------------------- | -------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `/`                             | Home           | Library shelves, and Spotify shelves in the desktop app. [Details](#home)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `/albums`                       | Album grid     | Virtualized grid. Sort and filter (genre, decade, hi-res). A–Z jump. A card's hover Play starts the album; while that album is the selected player's current one it becomes Pause, or Resume when paused, and stays visible (`CardPlayButton`)                                                                                                                                                                                                                                                                                                                                       |
| `/albums/:id`                   | Album detail   | Cover, metadata, location (music folder › album folder, linked to the folder browser; full path on hover; size and file count), format badges (and a ZIP badge for albums played from a zip archive, also on album cards), disc/track list. Play, shuffle, add to queue and play next actions. Track menus everywhere have "File info" (file name, path, format and quality, size, ReplayGain); hovering a title shows the file name                                                                                                                                                 |
| `/artists`, `/artists/:id`      | Artists        | List, then a detail page with a heart, a 1–5 rating and sections (albums, compilations, appears on)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| `/genres`                       | Genres         | All genres, each linking to its albums                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| `/genres/:id`                   | Genre          | Albums in the genre                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| `/folders/*path`                | Folder browser | Filesystem view for folder-organized libraries. Zip archives show an archive icon and a ZIP badge, without the `.zip`                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| `/playlists`, `/playlists/:id`  | Playlists      | Create, reorder with drag and drop, delete. A card's hover Play starts the playlist                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| `/favourites`                   | Favourites     | Starred tracks, albums and artists. A heart on album, artist and now-playing pages and on track rows stars them; albums, artists and the playing track also take a 1–5 rating                                                                                                                                                                                                                                                                                                                                                                                                        |
| `/history`                      | History        | Most played tracks, then every play with its time and player, 50 at a time                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| `/search?q=&in=`                | Search         | Grouped results, and Spotify results in the desktop app. [Details](#search)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| `/now-playing`                  | Now playing    | Large art, technical info (codec, rate, depth, bitrate, "bit-perfect" or "transcoded" badge, ZIP badge, path with a copy button for the full path), then the album's tracks, unless it has only one; a click plays the album from there                                                                                                                                                                                                                                                                                                                                              |
| `/queue`                        | Queue          | Drag-to-reorder, remove, clear, save as playlist. In the desktop app, while the player bar shows Spotify, a list of Spotify's upcoming tracks instead (the Soloist's pushed queue, or the account's from the app's `/desktop/spotify/queue`); a click on a row skips ahead to it with as many Nexts, sent one after another (Spotify has no call to play a queued track, so each skipped track may sound for a moment), and each row has the track menu; a track added from that menu shows after the list refreshes (it cannot be removed or reordered, Spotify has no call for it) |
| `/devices`                      | Devices        | Players, and Spotify Connect devices in the desktop app. [Details](#devices)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| `/spotify`, `/spotify/:section` | Spotify        | In the desktop app only. [Details](#spotify)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| `/settings`                     | Settings       | Music folders, rescan, ReplayGain, ListenBrainz, protocols, about, and Spotify in the desktop app. [Details](#settings)                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `/account`                      | Account        | With logins on: change password, sessions, API tokens and app passwords (each secret shown once, with a copy button), sign out                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| `/users`                        | Users          | With logins on, admins only: add, rename, promote, delete, set a new password                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| `/login`, `/setup`              | Login, setup   | With logins on, outside the normal layout. Setup asks for the code from the server log. Any `401` comes back here, then returns to the page it left                                                                                                                                                                                                                                                                                                                                                                                                                                  |

### Home

Shelves: recently added, recently played, most played, favourite albums, random
albums. In the desktop app with a connected Spotify account, two more follow
(`SpotifyHomeShelves`, also when the library is empty): "Recently played" and
"Your playlists" under the Spotify logo (not the ones Spotify owns), each a
snap-scroll row of the first 20 cards, from the Spotify home's own queries
(`['spotify-recent']`, `['spotify-playlists']`; the recent entries and their
opening and playing are `useSpotifyRecent`). A card opens on `/spotify` through
`useSpotifyBrowse`, its Back returning to the Spotify home; its hover Play
starts it. A shelf that fails shows its error and leaves the other and the
library's; elsewhere there are none, and none query Spotify

### Search

Grouped results (artists, albums, tracks). Instant search with a 150 ms
debounce. In the desktop app with a connected Spotify account
(`useSearchScope`), it also searches Spotify: chips **All / Library / Spotify**
(buttons with `aria-pressed` in a group labelled "Search in") set `in`
(`library`, `spotify`, absent for All) with `router.replace`, and a reload or
Back keeps it. All shows the library's sections (`h2`), then an `h2` "Spotify"
group with the Spotify results (`SpotifySearchResults`, sections as `h3`);
Library shows the library alone and asks Spotify nothing; Spotify shows the
Spotify results alone (`h2`) and asks the library nothing. Spotify is asked 300
ms after the URL's term settles from typing, at once on Enter, a picked recent
search or any other way to the URL (`useSpotifySearch`'s `settled`, module state
since the view is remounted for every URL). "No results" only when every group
shown is empty; a failed Spotify search shows its error in its group and leaves
the library's. A result used (a library link followed, a library album or track
started, a Spotify song or album started or an album or artist opened; not a
library row's star or menu, nor a card's pause or resume) remembers the search
with its scope. Elsewhere (a browser, or no connected account) there are no
chips, no Spotify group and no Spotify request, and `in` is ignored

### Devices

**Players**: discovered players with status, driver, profile and rename. A
player reachable through UPnP and Squeezelite shows once, with a Protocol
switch. "Move playback here" moves whatever is playing (the selected player's
session, or else any playing one) to that player. In the desktop app, **Spotify
Connect** below: the account's devices, as the output picker lists them
(`useSpotifyOutputs`), with "Use" (restricted ones greyed out); the Soloist's
row marks it and shows its state ("Ready", "Playing"). A separate Soloist notice
appears only when something needs doing (off, not installed, unsupported,
unreachable, expired, failed) or when the account lists no Soloist row, such as
"Pick 'name' in the Spotify app"; the remote-Soloist warning stays. One output
is marked, as in the picker: Brassy's selected player, or Spotify's device while
the bar shows Spotify; "Use" on a player shows Brassy in the bar. The section
holds a `page` watch of the Spotify state. "Use" shows the playback on the
chosen device at once, until the app reports it there, the transfer fails or 10
s pass. Each player and Spotify device shows an icon for its kind
(`lib/deviceIcon.ts`)

### Spotify

In the desktop app only; elsewhere the route goes home and the entry is hidden.
What plays on the connected Spotify account, on any Spotify Connect device, or
on the app's Soloist when there is no account, the account plays on it, or the
account plays nothing and the Soloist still holds a track, paused (Soloist
pushes its changes, so the page follows it rather than the Web API, and sends
the controls to it): cover, title linked to open.spotify.com and a "Paused"
mark, with no transport, seek or volume of its own (the player bar has them).

With a connected account the page opens on the home (below); what plays shows
only after a click on the player bar's Spotify cover or title
(`useSpotifyBrowse`'s `showPlaying`, kept while the app runs), because Spotify
keeps reporting the last track and context after a pause. Then, while the
playback reports a context that is an album, a playlist, Liked Songs
(`collection`) or an artist, the page is that context's (`SpotifyDetail`): a
header with its type, cover, name, owner, track count, running time (only when
every track is listed), the "Playing on Spotify" line and "Open in Spotify",
then its tracks from the app's `/desktop/spotify/context`, fetched on demand and
cached per URI for 5 minutes. The playing track is in the accent colour and
scrolled into view; clicking a row, or pressing its title button, plays it in
the context through the account (`POST /desktop/spotify/player/play` with
`contextUri` and `offsetUri`), except on a restricted device or without an
account. At most 500 tracks are listed, then "and N more in Spotify". A
playlist, Liked Songs or an artist's popular tracks also show each track's album
(an episode shows none): a column after the title with a heading row ("#",
Title, Album, a clock icon for the length) when the list is at least 36rem wide
(a container query on the list, not the window), else "Artists · Album" in the
subtitle; an album page shows neither. A track with an album name but no
`albumUri` (a local file, the Soloist's popular tracks) shows it as text. When
the app gives no list, or an empty one, the playing track shows alone, with a
"Spotify needs your permission" notice whose **Allow access** starts the sign-in
(`SpotifyAllowAccess`; a sign-in without the scopes that kind of list needs: the
playlist scopes for a playlist, `user-library-read` for Liked Songs, none for an
album or an artist) or "Spotify doesn't share this list's tracks with apps" (not
for an artist; its popular tracks come from `/desktop/spotify/artist-page`
(`['spotify-artist-page', uri]`, asked only on the artist's page), under
"Popular", where a click plays the list from that track (`trackUri` and
`nextUris`, since Spotify starts no artist at a track); without them, they are
listed, without clicks, from the Soloist's queue as the store collects it: the
tracks `source: context` of the Soloist's `previous`, playing and `upcoming`
entries, kept in the list's order while the Soloist plays that artist, and
dropped for another; a Soloist context `spotify:list:<segment>:artist_<id>`
stands for `spotify:artist:<id>`, also when the account reports none), or a
failed fetch's error. With a connected account, an artist that plays also lists
its albums and singles with "Show more albums", as an opened artist does
(below), under the Soloist's popular tracks when there are any. While the page
follows the Soloist, the context is the Soloist's (its own name and cover, to
verify; without an account, no list). The same answer brings "Artist playlists",
"Featuring <name>" and "Fans also like" under the releases
(`SpotifyArtistMore`), each left out when empty. Any other context, or none,
shows the track alone.

Spotify's logo (`SpotifyLogo`) is the title of the Spotify page and the heading
of the Spotify search results, and tops the Spotify queue and the Home's Spotify
shelves; the player bar shows its icon, which links to the playing track on
open.spotify.com.

An explicit track or episode has an "E" badge after its title (`ExplicitBadge`)
in every list, the now-playing track and the player bar; the Soloist doesn't
report it, so its playing track gets it from `/desktop/spotify/track` and its
queue shows none.

An album's page ends with its release date and copyright statements
(`SpotifyCopyrights`; © or ℗ is added to a statement that comes without its
symbol).

The page has no search box of its own: with a connected account, the top bar's
search covers Spotify (`/search` above), where the app's
`/desktop/spotify/search?q=` answers songs, albums and artists, 10 of each,
cached per term for 5 minutes (vue-query key `['spotify-search', term]`); a
blank term sends nothing. "Show more" under a section fetches that type's next
page (`type=`, and `offset=` the last page's `next`) and appends it, until
Spotify has no more. Clicking a song, or pressing its title button, plays it
alone (`POST /desktop/spotify/player/play` with `trackUri`), on the device a
context row would play on; with no device to start on or on a restricted one,
songs only show.

Clicking an album or an artist, or Enter on it, opens it on `/spotify`
(`SpotifyDetail` with a `target`, the same view as the playing context), with a
home button that clears the opened pages, hides what plays and goes to
`/spotify`, and a Back button; opened from an artist's albums, an album's Back
returns to the artist. Back past the first opened page returns to the search URL
it was opened from, scope included (`useSpotifySearch`'s `from`, set by
`useSpotifyBrowse().open` on `/search` and cleared by a fresh open elsewhere),
else to the home or section. An open from any page but `/spotify` (the search,
the Home, the queue, the player bar) starts a fresh stack and hides what plays,
so its Back never shows a page left open earlier. The opened item has the
playing context's header (type, cover, name, owner, track count, running time,
"Open in Spotify"; an album opened from an album result or card, or a song's
album name, names its artists instead of the owner, each opening that artist;
without a cover, an icon for its type: a heart for Liked Songs, a list for a
playlist, a round person for an artist, a disc otherwise). When it is not what
plays, the header has a **Play** button and no "Playing on Spotify" line; when
it is, that line replaces **Play**, a paused one shows **Resume** (the store's
`play`, which continues where it stopped, not from the first track), and the
playing track is scrolled into view. An album lists its tracks from
`/desktop/spotify/context` (same cache key as the playing context,
`['spotify-context', uri]`); a row plays it inside the album (`contextUri` and
`offsetUri`), and **Play** plays the album from its first track (`contextUri`
alone). An artist lists its albums, then its singles and EPs, its compilations
and the releases it appears on, from `/desktop/spotify/artist-albums?id=&group=`
`album`, `single`, `compilation` and `appears_on`: a list each, since Spotify
sends a group only after the whole one before it, each 10 per page with its own
"Show more" (`offset=` the last page's `next`); an appearance's card names that
release's artists before its year, and a card opens that album, and **Play**
plays the artist (`contextUri` alone), as Spotify decides what it starts with.
Spotify no longer lists an artist's tracks, so an artist shows albums. An artist
opened from a name, or listed in recently played, has no image of its own, so
its page and its card fetch the artist's context (`/desktop/spotify/context`,
the same cache key as the opened page) and show its image and name. The artist
and album names of a song, in the search, an album, the playlist, Liked Songs
and popular-track lists, the playing context, the queue, the now-playing track
and the player bar, and the artists of an album card in the search, saved albums
and recently played, are links (`SpotifyArtists`, `SpotifyAlbumLink`) that open
that artist or album the same way, from any page (the player bar's goes to
`/spotify` first); the tracks carry `artistUris` and `albumUri`, and a track the
Soloist reports by names only gets them from `/desktop/spotify/track?id=`. Rows
and Play are only offered where a song would play (a device to start on, not a
restricted one).

An album or artist the library holds is marked (`POST /api/v1/library/match`,
with the matching rules in
[ARCHITECTURE.md](ARCHITECTURE.md#library-service-internallibrary)). The header
of an album page, whose artist comes from the card or result that opened it, or
from the playing track, and of an artist page shows **In your library**, or
**Possibly in your library** for another edition of the album, linking to the
local album or artist, with **Play from library**, which plays the local copy on
the active Brassy player, on a line of their own below Spotify's buttons. Album
cards in the search, saved albums and an artist's releases show an "In library"
or "Possibly" badge below the card's text that opens the local album. The
lookups of one render go out together, up to 50 per request (`useLibraryMatch`),
cached for 10 minutes under `['library-match', artist, album]` and refetched
when the library changes.

With a connected account, each track row of the context lists, of the search's
songs and of the lone playing track has a "…" menu (`SpotifyRowMenu`, after the
length; visible on hover and keyboard focus, always on touch widths; none for a
local file) with **Add to queue** (`POST /desktop/spotify/queue`, on the start
device only while the account plays nothing; disabled where a play would be)
and, for a track (not an episode), **Save to Liked Songs** or **Remove from
Liked Songs**, which reads "…" until `GET /desktop/spotify/library/contains` has
answered on opening (`PUT` or `DELETE /desktop/spotify/library`); Escape and an
outside click close it. The row's play target is a button on its title, so the
menu is no interactive element inside another; a click elsewhere on the row
still plays it. Each action uses the track's `linkedFrom` URI when it has one,
toasts its result or the error, and refreshes the queue or the Liked Songs list.
**Add to playlist…** (tracks and episodes) opens a dialog
(`SpotifyAddToPlaylistDialog`) that lists the account's playlists Spotify takes
adds to (`writable`: owned or collaborative), from the home's
`['spotify-playlists']` pages with "Show more" (a failed page is toasted), each
with its cover and, for one the account owns, its track count; choosing one adds
the item (`POST /desktop/spotify/playlists/{id}/items`), closes the dialog and
refreshes that playlist and the list. A name in its "New playlist" field asks
for a private playlist (`POST /desktop/spotify/playlists`; Spotify has made it
public whatever is sent, see BACKLOG.md) and adds the item to it; a failure
keeps the dialog open with the error toasted, and when the playlist was made but
the add failed, the toast says so, the field clears and the new playlist is
listed first, so it is picked from the list rather than made twice.

The header of an opened or playing album has a heart that saves it to the
account's library or removes it, and that of an artist or of a playlist the
account does not own (its `ownerId` against the state's account `id`) a
**Follow** / **Following** button; Liked Songs and an owned playlist have none.
Each asks `GET /desktop/spotify/library/contains` once when the page opens
(cache key `['spotify-library', uri]`, 5 minutes, with the canonical
`spotify:album:`, `spotify:show:`, `spotify:artist:` or `spotify:playlist:`
URI), changes at once through `PUT` or `DELETE /desktop/spotify/library`, and is
put back with the error toasted when Spotify refuses; saving an album refreshes
`['spotify-saved-albums']`, saving a show `['spotify-saved-shows']`, following a
playlist `['spotify-playlists']`, following an artist
`['spotify-followed-artists']`.

An opened show (`SpotifyDetail` with a `show` target; `/desktop/spotify/context`
answers its episodes newest first) has the type label "Show", its cover and name
and the episode count in place of an owner (Spotify no longer gives a
publisher), "Open in Spotify" and a heart ("Save show" / "Remove show from
library", toasts "Show saved" / "Show removed from library", `spotify:show:`
through `PUT`/`DELETE /desktop/spotify/library`). Its rows show the name and
length with the row menu (Add to queue, Add to playlist), and a row, like
**Play** (the first episode, offered only when episodes are listed), plays that
episode alone (`trackUri`, never the show as a `contextUri`, as Start Playback's
contexts do not include shows, to verify); a playing episode keeps showing as a
lone track, as `show` is not one of the contexts the page lists.

The header of a playlist the account owns (`ownerId` equals the account's `id`)
instead has a "…" menu (`SpotifyPlaylistMenu`) beside the buttons: **Edit
details** opens a dialog (`SpotifyPlaylistEditDialog`, teleported to the body)
with the name (1 to 100 characters), and the description, prefilled from the
context (visibility is not offered: Spotify's update call answers 200 but
ignores `public` for this app, as tried in both directions), and **Change
cover**, an image picker whose pick is cropped to a square and shrunk in the
browser (`lib/playlistCover.ts`, a canvas, no library) to a JPEG of at most 256
KB of base64, with a preview (a file the browser cannot read as an image, or
that cannot be shrunk enough, shows an error in the dialog and sends nothing;
cancelling the picker keeps an earlier pick). **Save** is enabled by a changed
field or a picked cover alone, sends only the changed fields
(`PUT /desktop/spotify/playlists/{id}`, skipped when only the cover changed) and
then the cover (`PUT /desktop/spotify/playlists/{id}/image`, `{jpegBase64}`),
closes, toasts "Playlist updated" once (with a cover, adding that Spotify can
take a moment to show it) and refreshes the playlist's context and
`['spotify-playlists']`; when the cover fails after the details were saved, the
dialog stays open with the cover error in it and a retry sends only the cover
(to verify with a real account: Spotify's acceptance of the upload); **Delete
playlist** asks "Remove <name> from your library?" and, on confirming, removes
it (`DELETE /desktop/spotify/library`, Spotify's delete is an unfollow), toasts
and goes back (an opened page's Back, or the home for the playing context). A
refused save or delete keeps its dialog open with the error toasted. Another
user's playlist (collaborative or not) and Liked Songs have no such menu.

When such a playlist is listed whole (the context's `complete`: no item cut off
past 500 or skipped, so a row's index is its position), its rows can be edited
too: each row's menu adds **Remove from playlist**
(`DELETE /desktop/spotify/playlists/{id}/items` with the row's URI, every copy
of which Spotify may remove, to verify), **Move up** and **Move down** (disabled
on the first and last row), and a grip in the number cell, shown on hover, drags
the row to a new place with the drop line of the library's playlists; the grip
is not part of the play target, so dragging or clicking it plays nothing. A move
shows at once and sends `PUT /desktop/spotify/playlists/{id}/items` with
`rangeStart` and `insertBefore`, counted in the order before the move. Each edit
sends the context's `snapshotId` and keeps the one Spotify answers, also when
the refetch then fails; afterwards the playlist's context and
`['spotify-playlists']` are fetched again, and the edit controls are disabled
until Spotify has answered and that refetch has ended, also after a refused
edit; when the refetch fails they come back on the list shown, and a retry that
Spotify refuses fetches the playlist again. A remove toasts once the list is
back, from what it holds: "Removed from <name>", "Removed N of M copies from
<name>" when copies remain, or that Spotify took the removal but the playlist
still lists the track; with no list back (a failed refetch) it toasts "Removed
from <name>" on Spotify's answer alone. A refused edit is put back with the
error toasted and the playlist fetched again, so a playlist changed elsewhere
("The playlist changed, reload") shows its new order. A truncated or partial
list, another user's playlist and Liked Songs have no such controls. These calls
need the permissions Spotify now asks for, so the Spotify page asks to reconnect
once; until then every action here but Add to queue answers "Reconnect Spotify
to allow this".

While an opened album or artist shows, the playing context or track is hidden
(`useSpotifySearch`'s `open` with something opened: set by opening an album or
artist from any name; cleared by Back past the last opened page, and by a click
on the player bar's Spotify cover or title, which keeps the opened pages); the
playing track is marked in the song and album rows as in the context (accent
colour, `aria-current`, the same match: URI, `linkedFrom`, or name, artists and
length within 2 s, `findPlaying` in `lib/spotifyTrack.ts`). The opened pages and
the flag stay when the page unmounts, so a return to the tab finds them; without
an account the flag hides nothing. A failed search shows its error; a search
with no Spotify results says so.

With a connected account, no opened page showing and what plays not opened from
the player bar, the page shows the home (`SpotifyHome`): rows of recently played
(`/desktop/spotify/recent`, cards that open or play the album, playlist, artist
or Liked Songs, or just play a track played from none; an album's card names the
album's own artists and a track's card the track's, each opening that artist),
with "Show more" while Spotify has older plays (`before=` the last answer's
`before`; an infinite query, and an entry whose context an earlier page shows is
dropped; whether Spotify returns plays older than the newest 50 is to verify),
"Made for you" (the mixes from `/desktop/spotify/made-for-you`,
`['spotify-made-for-you']`, which the page waits for only while the switch for
them is on; without any, the playlists with `spotifyOwned`, only when there are
some, to verify), your playlists (`/playlists`), saved albums (`/saved-albums`)
and top artists (`/top-artists`); each is its own query (`['spotify-recent']`,
`['spotify-playlists']`, `['spotify-saved-albums']`, `['spotify-top-artists']`,
5 min), so a failure or an `unavailable: "reconnect"` (the `SpotifyAllowAccess`
notice) affects that row only, and an empty row is left out. Playlists and saved
albums page by 20 with "Show more" (`offset=`); a card opens through
`useSpotifyBrowse` (`SpotifyDetail` lists a playlist or Liked Songs as it lists
an album) and its hover Play starts it with `contextUri`.

The page has sections, one list of them (`lib/spotifySections.ts`) read by the
sidebar, the tab strip and the view: Home (`/spotify`), Playlists
(`/spotify/playlists`), Liked Songs (`/spotify/liked`), Albums
(`/spotify/albums`), Artists (`/spotify/artists`) and Podcasts
(`/spotify/podcasts`); a `section` the list doesn't know shows the home. On any
Spotify URL the sidebar lists them under its Spotify entry, indented, in a list
labelled "Spotify" (the Spotify entry stays active on each); below 768 px, where
the sidebar is hidden, a scrollable tab strip of the same sections ("Spotify
sections") tops the page instead. In both, the current section comes from the
URL's `section` (`aria-current="page"`), not from the links' active classes,
which would mark Home on every section. In place of the home, a section shows
(`SpotifySectionPage`, under the same conditions): Playlists, all the account's
playlists in the home's grid with "Show more", "Made for you" apart when there
are any; Albums, the saved albums; Artists, the 20 top artists with no "Show
more", then under "Following" the artists the account follows
(`/followed-artists`, 20 a page by the `after` cursor,
`['spotify-followed-artists']`, "Show more" while Spotify has more; an empty
list says so, a sign-in without `user-follow-read` shows the reconnect notice);
Liked Songs, `SpotifyDetail` for `spotify:user:<account id>:collection`, behind
a spinner until the state names the account `id`; Podcasts, the saved shows
(`/saved-shows`, 20 a page by `offset=`, `['spotify-saved-shows']`, "Show more";
an empty list says so) as cards with no hover Play, which open the show. The
grids use the home's queries (`useSpotifyRows`), so the two share one cache;
unlike a home row, an empty list says so. Any change of section (a sidebar link,
a tab, the browser's Back or Forward), and a link to the section already shown,
clears the opened pages and what plays, so it lands on the section itself (the
player bar's Spotify cover and title, which go to `/spotify`, still show what
plays from any section); an item opened from a section opens in place as from
the home, and its Back returns to the section.

A card whose URI is what Spotify plays (`contextUri` of both, so an artist
matches the Soloist's `spotify:list:…:artist_<id>`) shows Pause in its place, or
Resume while paused, and stays visible; the same holds for the cards of the
search and of an opened artist's albums.

No device list: a link sends device changes to the Devices page's Spotify
section (`/devices#spotify`), which is scrolled to once it shows. Polls the
app's `/desktop/spotify/state` every second while open and the window is
visible, and every 0.25 s for 4 s after a control

### Settings

Music folders (admins switch each one on or off; a folder that can't be found is
marked "Not found"), rescan, ReplayGain (mode, preamp, clipping prevention),
ListenBrainz (admins connect with a user token or disconnect; everyone sees the
connected user and an error when the token stops working), protocol toggles,
about (the server version, and in the desktop app its own version too). In the
desktop app only, a "Spotify (this app)" section sets up Soloist (off, run on
this Mac, or connect to a running one, with a warning for an address that isn't
this Mac) and the Spotify account (client ID, the redirect URI to register,
Connect and Disconnect), and has the switch "Spotify's own mixes
(experimental)", off by default and saved alone, which also lists the tracks of
playlists the account doesn't own, adds popular tracks, playlists and related
artists to an artist's page, and shows under it why the last request brought no
mixes; while it is on, or a sign-in is saved, "Sign in to Spotify" shows a code
and the link to approve it on, asks `/desktop/spotify/private/signin`
(`['spotify-private-signin']`) every 2 s until it ends, then shows why it
failed, if it did, and "Signed in" and "Sign out" while a sign-in is saved, even
an earlier one. The API key is never shown, and plain users can change it too,
since it is the Mac's own. Plain users see the rest read-only, without rescan
and about

## State (Pinia stores)

- `useDevicesStore`: the device list and the **active device ID**, which is
  persisted in `localStorage` per browser. The local player, listed first as
  "This browser", is the browser's own `browser:<clientId>`. In the desktop app,
  whose loopback proxy adds
  `<meta name="brassy-desktop-player" content="slimproto:<mac>">` to
  `index.html`, it is the app's own Squeezelite player instead, listed as "This
  computer". The local player is the default active device.
- `usePlayerStore`: the active session's state, kept up to date from WebSocket
  `player.state`. Progress is interpolated client-side between ticks.
- `useSpotifyStore`: in the desktop app only, the app's Spotify state from
  `/desktop/spotify/state`, polled every second while the window is visible
  (every 0.25 s for 4 s after a control). It polls on every page: `App.vue`
  holds a `background` watch, and the Spotify page, the Devices page's Spotify
  section and the open output picker add a `page` watch. The mode is sent as
  `?mode=`: the app's service polls Spotify fully while a `page` watch exists
  and slowly (the player's state only) otherwise. Outside the app it never
  polls. Its commands go one at a time, in order; a later play, pause, seek,
  volume, shuffle or repeat replaces one of its kind still waiting. Those show
  at once, until a reading taken after the command agrees, the command fails, or
  5 s pass. Its plays go through the account: `playInContext` (a track of an
  album or playlist), `playTrack` (a track alone) and `playContext` (an album,
  playlist or artist from its start). Each names the device it is given, else,
  with no account playback, the start device, and otherwise none, so Spotify
  plays where the account plays. `addToQueue` follows the same device rule for
  the account's queue and refreshes nothing, since it changes no playback.
- `useSpotifyLibrary` (in `composables/`, not a store): for what changes the
  account: the queue (`addToQueue`), Liked Songs (`setTrackSaved`, `isSaved`),
  album saves and follows (`setItemSaved`) and the account's playlists
  (`addToPlaylist`, `createPlaylistWith`, `updatePlaylist`, `deletePlaylist`,
  `removeFromPlaylist`, `movePlaylistItem`). Each change toasts its outcome and
  then invalidates what shows it; the edits of a playlist's items send the
  context's `snapshotId` and keep the one Spotify answers. Its file also holds
  `useLibraryState`, the header's saved or followed state (the
  `['spotify-library', uri]` query), and `libraryUri`, the canonical URI that
  key and the library calls take.
- `useScanStore`: scan progress from WebSocket `scan.progress`.
- `useToastsStore`: short messages at the bottom of the screen.
- The queue and other server data are not stores: they are `@tanstack/vue-query`
  queries, which the event stream invalidates (for example on `queue.changed`).
- `useAuthStore`: `GET /auth/status` (logins on or off, setup needed, who is
  logged in). A router guard uses it to send the user to the setup or login page
  and to keep plain users off admin pages.
- `useEventsSocket`: a composable that manages the WebSocket with reconnect and
  exponential backoff, and fans out events to the stores.
- `useBrowserPlayer`: wraps the `<audio>` element when "This browser" is the
  active device, and reports status back. The desktop app plays through its own
  player, so there the UI registers no browser player (no `player=1` on the
  event stream). It registers `navigator.mediaSession` handlers for next,
  previous and seek, which act through the server on the browser's own player
  id, never the selected device, and keeps `playbackState` and the position in
  step with the element. Play and pause keep the browser's default handling (to
  verify in Chrome and Safari).

## UX principles

- **The server is the brain.** Switching the device in the top bar shows _that
  player's_ queue and state.
- "Play next", "Add to end" and "Play now (replace queue)" are always available
  on any album, artist, track or folder.
- **Transfer and sync.** Move playback from one player to another while keeping
  the position, from the Devices page or with the move button next to a player
  in the top bar's device picker. Multi-room sync comes later with Slimproto.
- Show technical quality prominently: `FLAC 24/192` badges, plus a "bit-perfect"
  indicator.
- The folder view is a first-class citizen for people with well-organized folder
  trees.

## Design notes

- The visual direction is dark and artwork-forward. Accent color comes from the
  album art: a dominant color is extracted on the server and returned with the
  album as `artwork.color`. For Spotify, which has only a cover URL, the browser
  samples the cover itself (null, so the default accent, when the image host
  sends no CORS headers). The web UI clamps its brightness into a band per theme
  so it stays readable, and a colourless cover (grey, white or black) keeps the
  default accent.
- Keyboard shortcuts: `space` play/pause, `←`/`→` seek 10 s, `shift+←`/`shift+→`
  previous and next track, `/` focus search, `q` open the queue, `⌘[`/`⌘]` (Ctrl
  on other systems) back and forward, as the top bar's ‹ and ›. On a button
  reached with `Tab`, `space` presses it instead. The playback keys act on what
  the now-playing bar shows, and so do the media keys and the macOS Now Playing
  widget and the **Playback** menu in the desktop app.
- Accessibility: every control has a label, focus rings are visible, and
  `prefers-reduced-motion` is respected.
- Performance budget: under 200 KB JS gzipped for the initial load, and smooth
  scrolling for 10k albums (virtualized).

## Directory structure

```
web/
├── index.html
├── vite.config.ts
├── package.json
├── src/
│   ├── main.ts
│   ├── App.vue
│   ├── router/index.ts
│   ├── api/            # generated types + thin fetch client
│   ├── stores/         # auth, devices, nowPlayingSource, player, scan, spotify, toasts
│   ├── composables/    # useEventsSocket, useBrowserPlayer, usePlayback, useNowPlayingSource, useKeyboard, …
│   ├── components/
│   │   ├── layout/     # TopBar, AppSidebar, MobileNav, NowPlayingBar, DevicePicker
│   │   ├── library/    # AlbumCard, AlbumGrid, TrackList, ArtistChips, FileInfoDialog
│   │   ├── account/    # CredentialList (API tokens and app passwords)
│   │   ├── playlists/  # AddToPlaylistDialog, PlaylistNameDialog
│   │   ├── settings/   # one component per section of the Settings page
│   │   ├── spotify/    # the desktop app's Spotify page, Devices section and Settings section
│   │   └── common/     # MediaCard, DetailHeader, PageHeader, TrackRow, IconButton, SelectMenu, ModalDialog, SliderBar, FormatBadge, CopyButton
│   ├── lib/            # plain helpers: formatting, colours, storage, desktop detection, …
│   ├── views/          # one per route
│   └── styles/main.css # @import "tailwindcss"; theme tokens
└── embed.go            # package web; //go:embed all:dist
```
