# Protocols

This document answers two questions: _which protocols should the server speak_,
and _how is each one implemented_.

## TL;DR

**Yes, support several protocols, behind a protocol-agnostic core.** The plan
is:

| Priority      | Protocol                                                   | Server role                                            | Why                                                                                                                                                                                                                                                                                                                           |
| ------------- | ---------------------------------------------------------- | ------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **1 (MVP)**   | **UPnP AV / DLNA**: AVTransport and RenderingControl       | **Control point** that drives the WiiM's MediaRenderer | This is the most reliable way to get bit-perfect, gapless, server-controlled playback on a WiiM. The queue lives in our server and the web UI is the remote.                                                                                                                                                                  |
| **1b**        | **UPnP AV / DLNA**: ContentDirectory and ConnectionManager | **MediaServer**                                        | The WiiM Home app, BubbleUPnP, mconnect and similar apps can browse the library directly.                                                                                                                                                                                                                                     |
| **2**         | **Slimproto** (Squeezebox protocol)                        | **Server** for Squeezebox-protocol players             | The server owns the queue and players stay thin. WiiM firmware has reportedly added a Squeezebox-protocol client (_check that your device and firmware version have it_). Slimproto gives a richer control channel than UPnP, plus multi-room sync. It also works with piCorePlayer, Squeezelite and old Squeezebox hardware. |
| **3**         | **OpenSubsonic** REST API                                  | **Server**                                             | Mobile and desktop apps such as Symfonium, Substreamer, Feishin and Supersonic. Symfonium can also send audio to the WiiM over UPnP (to verify).                                                                                                                                                                              |
| helper        | **LinkPlay HTTP API**                                      | Client                                                 | WiiM-specific extras: device info, precise volume, presets, input source. This is unofficial, so it is only used as an add-on to UPnP.                                                                                                                                                                                        |
| later / maybe | Chromecast, AirPlay 2                                      | Sender                                                 | Not needed for a WiiM. AirPlay 2 is limited to 16/44.1 ALAC, and Cast sender support in Go is immature.                                                                                                                                                                                                                       |

### Why the server owns the queue (control-point model)

A DLNA setup normally has a "3-box" model: server, renderer and a separate
control app. If we embed the **control point in the server**, we get the
following:

- The queue, shuffle, repeat, history and "now playing" live in one place, so
  they survive when the phone sleeps and every browser tab shows the same state.
- Gapless playback works because we push the next track early with
  `SetNextAVTransportURI`.
- The server is the brain and players are thin, so switching controllers never
  loses state.

## WiiM capabilities (partly verified on hardware)

The control point is tested in CI against a fake renderer
(`internal/player/upnp/upnptest`) and has been used on a **WiiM Pro Plus** with
firmware 4.8.827634 (released August 28, 2026). The "Result" column records what
those sessions showed; everything still marked "to verify" is an expectation,
not a fact. The WiiM Pro Plus is the device Brassy is tested on; other WiiM
models (such as the WiiM Pro) are expected to behave similarly but have not been
tested. Fill in the remaining rows, with the firmware version, from the hardware
checklist in [DEVELOPMENT.md](DEVELOPMENT.md#testing-strategy).

| Item                                                           | Expected                                                                                                       | Verify how                                                                    | Result                                                                                                                                                                                                                                     |
| -------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| UPnP MediaRenderer                                             | Yes (AVTransport:1, RenderingControl:1, ConnectionManager:1)                                                   | Device Spy or `gssdp-discover`                                                | WiiM Pro Plus: yes, discovered and driven over AVTransport and RenderingControl                                                                                                                                                            |
| Appears in the device picker within 5 s                        | Yes (M-SEARCH is sent 3 times at start-up, then again after 10, 30 and 60 s while a known renderer is missing) | Start Brassy, open the device menu                                            | WiiM Pro Plus: usually found 0.2–2 s after start-up. It occasionally ignores the whole start-up burst; the 10 s retry then gets a reply                                                                                                    |
| `SetNextAVTransportURI`                                        | Expected to work, but gapless behaviour varies by firmware                                                     | Play a gapless album and listen at the track boundaries                       | WiiM Pro Plus: yes, no audible gap between tracks                                                                                                                                                                                          |
| GENA `LastChange` events                                       | Expected for AVTransport and RenderingControl                                                                  | Debug log shows no "polling only" message                                     | to verify                                                                                                                                                                                                                                  |
| FLAC                                                           | Up to 24-bit/192 kHz                                                                                           | `GetProtocolInfo` sink list (shown on the Devices page), then play test files | WiiM Pro Plus: 16-bit/44.1 kHz plays; hi-res to verify                                                                                                                                                                                     |
| WAV / AIFF / ALAC / AAC / MP3 / OGG                            | Most of these are expected to work                                                                             | `GetProtocolInfo` plus test files                                             | WiiM Pro Plus sink list: WAV, MP3, WMA, AAC (ADTS, M4A), AC3, Ogg, APE, FLAC (no AIFF); playback to verify                                                                                                                                 |
| DSD (DSF/DFF), APE, WavPack, Opus                              | Uncertain or unlikely                                                                                          | Transcode to FLAC if they aren't in the sink list                             | WiiM Pro Plus sink list has APE, not DSD, WavPack or Opus; playback to verify                                                                                                                                                              |
| Max sample rate                                                | 192 kHz                                                                                                        | Test files at 352.8/384 kHz should be downsampled                             | to verify                                                                                                                                                                                                                                  |
| Volume range                                                   | 0–100 on RenderingControl `Master`                                                                             | Compare UI and WiiM Home app                                                  | WiiM Pro Plus: reported and set over RenderingControl; comparison with the WiiM Home app to verify                                                                                                                                         |
| Switching to Spotify detaches the session                      | `CurrentTrackURI` changes to a foreign URI                                                                     | Start Spotify Connect while Brassy plays                                      | WiiM Pro Plus: yes. It pauses, stops, reports a `spotify:track:…` URI, and the session detaches once that plays                                                                                                                            |
| Now-playing metadata and art in the WiiM Home app              | From the DIDL-Lite sent with each URI                                                                          | Check the app while Brassy plays                                              | WiiM Pro Plus: yes, track info and album art shown correctly                                                                                                                                                                               |
| Browse and play from Brassy's MediaServer in the WiiM Home app | Lists UPnP media servers and plays from them                                                                   | Open the app's media server list, browse, play                                | WiiM Pro Plus with the iOS app: yes; the server is listed once it has content, browsing and art work, and the WiiM streams from Brassy                                                                                                     |
| Slimproto client                                               | Present on recent firmware (check yours)                                                                       | WiiM Home app settings, or the player appearing on TCP 3483                   | WiiM Pro Plus: yes, a squeezelite 1.9.9 build; connects, plays gaplessly, pauses and resumes, and applies `audg` gain; it ignores a `strm s` sent right after connecting (see [Slimproto](#observed-on-a-wiim-pro-plus-firmware-48827634)) |
| LinkPlay HTTP API                                              | `https://<ip>/httpapi.asp?command=getStatusEx`                                                                 | `curl -k`                                                                     | The driver calls it; what a WiiM answers: to verify                                                                                                                                                                                        |
| LinkPlay `getPlayerStatus` `mode` values                       | 31 = Spotify Connect, 40 = line in, 43 = optical (community docs)                                              | Switch inputs and compare                                                     | WiiM Pro Plus: 31 while Spotify Connect plays and while it is paused, 34 while its Squeezelite client plays Brassy; 40 and 43 still to verify                                                                                              |

### Observed WiiM Pro Plus behaviour

Seen in trace logs (`--log-level trace`) while testing Brassy on a WiiM Pro Plus
with firmware 4.8.827634; other firmware versions may behave differently. Each
is handled by the session or the UPnP driver, and reproduced by
`fakerenderer -wiim` and the integration tests.

| Behaviour                                                                                                                                               | How Brassy handles it                                                                                                               |
| ------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------- |
| Reports `THIRD-DLNA` as `CurrentTrackURI` and `TrackURI` while playing our stream                                                                       | Non-URI values are ignored; `AVTransportURI` or `GetMediaInfo` gives the real URI                                                   |
| Reports the track's full duration as `RelTime` whenever stopped, even mid-track, and briefly as `PLAYING` at that position while another app takes over | End of track is judged from Brassy's own position estimate; a `PLAYING` report at the very end that Brassy did not start is ignored |
| Reports `STOPPED` for a moment while seeking, and the old position, 0:00 or the duration first                                                          | Contradicting reports are ignored until a position near the target arrives                                                          |
| Right after a track switch, reports the new URI with the previous track's position                                                                      | After every load, far-off positions are ignored until the start position is confirmed                                               |
| Ignores `Seek` sent while stopped before `Play`                                                                                                         | The resume position is sought again once it reports `PLAYING`, muted until then                                                     |
| Starts playing when sent `Seek` while paused; a `Play` right after it can resume the old position                                                       | A seek while paused is kept until Play, then performed once playing, muted                                                          |
| Seeks by byte offset and lands up to about 2.5 s before the target                                                                                      | Positions within 3 s confirm a seek; the bar waits for it to catch up                                                               |
| Keeps reporting the same second for a moment while it rebuffers after a seek                                                                            | The bar starts only once the reported position advances                                                                             |
| The first `PAUSED` report can carry a position up to 2 s old; the accurate one follows                                                                  | While paused, reports less than 2.5 s off are ignored                                                                               |
| Can still answer `PLAYING` from a poll that started before a pause                                                                                      | Expectations stay in force for a second after the player confirms a command                                                         |
| Closes idle HTTP connections abruptly (`EOF`)                                                                                                           | Each SOAP request uses a fresh connection and is retried once                                                                       |

These findings feed a **device profile** (see Transcoding below). We never
hardcode assumptions: the renderer's `GetProtocolInfo` sink list is the primary
source of truth, and the profile adds overrides where a device under-reports or
over-reports what it can play.

---

## 1. UPnP AV / DLNA

Specs: UPnP Device Architecture 1.1, plus UPnP AV Architecture with
ContentDirectory:1/2/4, AVTransport:1/2, RenderingControl:1 and
ConnectionManager:1. The specs are public at openconnectivity.org.

### 1a. Control point (driving the WiiM)

**Discovery (SSDP)**

- M-SEARCH for `urn:schemas-upnp-org:device:MediaRenderer:1` on
  `239.255.255.250:1900`. Also listen for `NOTIFY ssdp:alive` and `ssdp:byebye`
  messages.
- Fetch the device description XML and record the friendly name, UDN,
  manufacturer (`Linkplay`/`WiiM`), the service control URLs and the event-sub
  URLs.
- Re-search every 5 minutes, and expire devices when the max-age runs out.
- After start-up, search again after 10, 30 and 60 s while a renderer seen in an
  earlier run is still offline. A renderer can miss the first burst, and the
  next regular search is minutes away.
- A renderer that answers but whose description cannot be fetched is logged as a
  warning, once per location until a fetch succeeds.

**Actions we use**

| Service           | Action                                                            | Purpose                                                     |
| ----------------- | ----------------------------------------------------------------- | ----------------------------------------------------------- |
| ConnectionManager | `GetProtocolInfo`                                                 | Find out which formats the renderer accepts (the sink list) |
| AVTransport       | `SetAVTransportURI(InstanceID=0, CurrentURI, CurrentURIMetaData)` | Load a track                                                |
| AVTransport       | `SetNextAVTransportURI`                                           | Pre-load the next track for gapless playback                |
| AVTransport       | `Play(Speed=1)`, `Pause`, `Stop`, `Seek(Unit=REL_TIME)`           | Transport                                                   |
| AVTransport       | `GetTransportInfo`, `GetPositionInfo`, `GetMediaInfo`             | Polling fallback                                            |
| RenderingControl  | `GetVolume`/`SetVolume(Channel=Master)`, `GetMute`/`SetMute`      | Volume                                                      |

**Eventing (GENA)**

- `SUBSCRIBE` to AVTransport and RenderingControl, with a callback URL on our
  HTTP server (`/upnp/event/{deviceUDN}/{service}`) and a 300 s timeout. Renew
  at about 80% of the timeout.
- Parse the `LastChange` XML (TransportState, CurrentTrackURI, AVTransportURI,
  Volume and so on).
- Some renderers drop subscriptions. As a backstop, **always poll**
  `GetTransportInfo` and `GetPositionInfo` every 1 s while playing and every 5 s
  while idle. Volume and mute are polled every poll cycle when RenderingControl
  has no live subscription, and every 10th cycle otherwise.
- Unknown subscriptions get `412 Precondition Failed`, so stale renderers stop
  sending events.
- Six consecutive failed polls take the renderer offline. An `ssdp:byebye`, or
  an expired announcement whose description can no longer be fetched, does the
  same.

**Gapless and queue advancement state machine**

```
Idle ──play(q[i])──► Loading ──TransportState=PLAYING──► Playing(i)
Playing(i) ── after start, if q[i+1] exists ──► SetNextAVTransportURI(q[i+1])
Playing(i) ── CurrentTrackURI == url(q[i+1]) ──► Playing(i+1)   (gapless handoff happened)
Playing(i) ── TransportState=STOPPED and position≈duration ──► play(q[i+1])   (no-gapless fallback)
Playing(i) ── STOPPED by user / other controller ──► Idle (keep queue)
```

- Track URLs include the track ID, a session token (`s=`) and a per-load
  sequence number (`n=`), for example `/stream/1234?s=3f2a…&n=7`, so
  `CurrentTrackURI` maps back to queue items without ambiguity, even when the
  same track is queued twice.
- The token and the last sequence number are saved with the session, so after a
  restart the renderer's current URI is still recognized. If the renderer is
  playing or paused on another of the session's queue entries (a gapless
  renderer moves on to the preloaded track by itself while Brassy is down), the
  session follows it and preloads the next entry. Sequence numbers resume 1000
  higher than the saved one, because they are saved lazily and new URLs must not
  repeat any the renderer still holds.
- "Ended" means the renderer reported `STOPPED` while we were playing, with our
  position estimate within 3 s of the track's duration. The renderer's reported
  position only counts when it is at most 3 s ahead of the estimate: a WiiM Pro
  Plus has been seen reporting the full track duration as `RelTime` whenever it
  is stopped, even mid-track. Any other `STOPPED` is a user or third-party stop
  and leaves the session idle at the position where it stopped, so play resumes
  there.
- If the WiiM's input is switched to another source (Spotify, TIDAL, optical),
  `CurrentTrackURI` no longer carries our session token. We mark the session as
  "detached" and stop driving it. This applies to an idle session too, so
  another app playing on the renderer (including the WiiM Home app playing from
  Brassy's own MediaServer, whose URLs carry no session token) is never shown as
  the session playing its own current entry. When that app plays a stream from
  this server (`/stream/{id}` on the address the session uses for the renderer,
  with or without a token), the session reports it as `external` (track, state,
  position and duration), so the web UI shows what is really playing. Position
  updates are sent when the state changes or the report strays more than 2 s
  from the running estimate; clients interpolate in between. Volume changes are
  still shown. Pressing play again in Brassy reclaims the renderer. For LinkPlay
  devices, `getPlayerStatus` reporting a non-network input mode also detaches
  (mode values 40 and 43 still to verify). That mode is polled less often and
  lags behind: after Brassy takes a WiiM Pro Plus back from Spotify, it can
  still report Spotify while our stream plays. So it is ignored while a load is
  in progress or when the renderer reports one of our stream URIs, and a new
  load clears it.
- If a renderer rejects `SetNextAVTransportURI`, or its SCPD doesn't list it,
  gapless is turned off for that renderer and the session falls back to loading
  the next track when one ends.
- `Play` is retried for up to about 2 s when a renderer answers
  `701 Transition not available`.
- The track duration from the scan is authoritative. A renderer's
  `TrackDuration` is used only when the library has none, because renderers can
  keep reporting the previous item's duration after switching. A renderer's
  position counts towards "ended" only for our current URI, and not while a seek
  is being confirmed. `STOPPED` or `TRANSITIONING` reports right after a `Seek`
  are ignored.
- SOAP, GENA and description requests use a fresh connection each time (embedded
  UPnP stacks close idle connections abruptly), and a SOAP call is retried once
  if the connection drops.
- Resuming at a position (transfer between players, resume after a restart)
  mutes the renderer, loads the track and sends `Seek` before `Play`; many
  renderers accept that on a stopped transport and start at the right place. If
  the first `PLAYING` report is not near the position, `Seek` is sent again (up
  to five times within 8 s, since renderers reject it while `TRANSITIONING`).
  The renderer is unmuted about 0.4 s after the seek, and always within 15 s.
  The temporary mute is not shown in the UI. A WiiM Pro Plus has been seen
  starting at 0:00 despite the early `Seek`, so it relies on the second `Seek`;
  it then reports `STOPPED` for a moment while it seeks. While loading, the
  session shows the resume position and ignores reports about any other URI (the
  renderer can still report what it played before, including a stream from
  before a restart). After the second `Seek`, `STOPPED` blips and `PLAYING`
  reports far from the target are ignored until the renderer reports a position
  near it.
- Renderers often report the old state for a moment after a command (a poll or
  event still saying `PLAYING` right after `Pause`, the old `RelTime` after
  `Seek`, the old volume after `SetVolume`). For 4 s after a command, the
  session ignores reports that contradict it, until the renderer confirms.
  Positions are reported in whole seconds, so a reported position less than 1.5
  s behind the session's running estimate does not pull the progress bar back.
  While paused, a report less than 2.5 s off in either direction is ignored, so
  pausing does not move the bar: a WiiM Pro Plus has been seen sending a first
  `PAUSED` report with a position from up to two seconds earlier, followed by
  the accurate one. The pause position is taken when `Pause` is sent, not when
  the renderer answers. Once the player confirms a command, the expectation
  stays in force for another second, because a poll that started before the
  command can still answer with the old state or position.
- After every load, reports more than 3 s from the start position are ignored
  until one is near it (for at most 4 s after the player starts): a WiiM Pro
  Plus reports the new URI with the previous track's position for a moment.
  Until the player confirms the start position, the session is published as
  `loading` and its position does not advance; the UI shows a spinner. Resuming
  from pause and seeking while playing hold the position the same way (shown as
  playing, not loading) until the renderer reports a position within 3 s of it:
  a WiiM Pro Plus seeks by byte offset and has been seen landing up to about 2.5
  s from the target, and reporting the old position, 0:00 or the track's
  duration first. A report within 3 s confirms the position, but the bar stays
  held (shown as playing) until the reported position advances and is less than
  1.5 s behind: a WiiM Pro Plus keeps reporting the same second for a moment
  while it rebuffers after a seek, and often lands a little before the target.
  The estimate then runs from the held position or the reported one, whichever
  is further, so the bar never steps back. A report more than 3 s off is
  adopted; with no confirmation at all, the estimate runs after 7 s.
- A WiiM Pro Plus starts playing when it is sent `Seek` while paused. So on
  renderers without `StartAt` support (UPnP), a seek while paused only moves the
  session's position, and the renderer's reports of its old position are ignored
  until `Play`. `Seek` right before `Play` is unreliable there (the `Play` can
  resume the old position), so `Play` then works like resuming after a move:
  mute, `Play`, `Seek` once the renderer reports `PLAYING`, unmute. The same
  applies when nothing is loaded: the renderer's old position is ignored and
  `Play` loads the track at the sought position. Right after a restart, a
  renderer that still holds one of the session's streams counts as loaded,
  because the session keeps its token. If playback is resumed from elsewhere
  (the device's own app), the session follows the renderer's position instead.
- For 5 s after any command, the control point polls every second even when the
  renderer is not playing, so state changes the renderer makes on its own are
  noticed without events.
- A renderer may report a placeholder instead of the track URI: a WiiM Pro Plus
  has been seen reporting `THIRD-DLNA` as `CurrentTrackURI` and `TrackURI` while
  playing our stream. Only values that are URIs (RFC 3986 scheme) count;
  otherwise `AVTransportURI` (from events, or `GetMediaInfo` when polling) is
  used, and a report without a URI never detaches the session. Stream URLs are
  compared by track ID, token and sequence number, not byte for byte.
- When the reported URI changes, the previous track's position is dropped, and a
  `STOPPED` event triggers an immediate poll, so a new track never starts at the
  old track's position.
- Session snapshots carry a `rev` that only increases; the web UI drops updates
  older than the one it has, because REST responses and WebSocket events can
  arrive out of order. The UI also holds a value the user just chose
  (play/pause, seek position, volume) until the player confirms it.

**Static renderers.** Networks that block multicast (VLANs, some mesh Wi-Fi) can
list description URLs in `upnp.renderers`. These are added at start-up and
re-checked on every search.

**DIDL-Lite metadata sent with each URI**

```xml
<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/"
           xmlns:dc="http://purl.org/dc/elements/1.1/"
           xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/">
  <item id="t:1234" parentID="a:56" restricted="1">
    <dc:title>Track title</dc:title>
    <upnp:artist>Artist</upnp:artist>
    <upnp:album>Album</upnp:album>
    <upnp:originalTrackNumber>3</upnp:originalTrackNumber>
    <upnp:albumArtURI>http://192.168.1.10:8080/art/a:56?size=600</upnp:albumArtURI>
    <upnp:class>object.item.audioItem.musicTrack</upnp:class>
    <res protocolInfo="http-get:*:audio/flac:DLNA.ORG_OP=01;DLNA.ORG_FLAGS=01700000000000000000000000000000"
         duration="0:04:12.000" size="41234567" bitsPerSample="24" sampleFrequency="96000"
         nrAudioChannels="2">http://192.168.1.10:8080/stream/1234?s=abcd</res>
  </item>
</DIDL-Lite>
```

- XML-escape everything. The metadata is itself XML-escaped once more inside the
  SOAP body.
- Always use an **IP address, not a hostname**, in URLs. Choose the interface on
  the same subnet as the renderer, and make it configurable with
  `advertise_address`.

### 1b. MediaServer (being browsed by apps)

- Advertise `urn:schemas-upnp-org:device:MediaServer:1` with ContentDirectory:1
  and ConnectionManager:1. Add `X_MS_MediaReceiverRegistrar` only if some client
  needs it.
- **Browse tree:**
  ```
  0 (root)
  ├── Albums            (A–Z, Recently added)
  ├── Artists           → albums → tracks
  ├── Album Artists     → albums → tracks
  ├── Genres            → albums
  ├── Years / Decades   → albums
  ├── Folders           (filesystem view)
  ├── Playlists
  └── Recently Played
  ```
- Implement `Browse` (both BrowseMetadata and BrowseDirectChildren, with
  StartingIndex and RequestedCount paging, TotalMatches and a SortCriteria
  subset) and `Search` (a subset of the `dc:title`, `upnp:artist` and
  `upnp:album` `contains` criteria, mapped to SQLite FTS).
- Return `GetSystemUpdateID` and bump it after each scan.
- Object IDs are stable and namespaced, for example `al:123`, `ar:45`, `t:6789`,
  `f:<hash>`, `pl:3`.
- Implementation (`internal/server/upnpcd`), enabled by `upnp.mediaserver`:
  - The device description is at `/upnp/ms/desc.xml`, with service descriptions
    at `/upnp/ms/{cds,cm}.xml`, control at `/upnp/ms/ctl/{cds,cm}` and events at
    `/upnp/ms/evt/{cds,cm}`. All of them are LAN-only when `lan_only` is set.
    The friendly name is `server_name`.
  - The UDN is a random UUID created on first start and kept in the `kv` table
    (`mediaserver_udn`), so apps keep recognizing the server across restarts.
  - SSDP: `ssdp:alive` for the root device, the UDN, the device type and both
    service types, sent twice at start-up and again every 14 minutes (max-age 30
    minutes), and `ssdp:byebye` on shutdown. M-SEARCH requests for `ssdp:all` or
    one of those targets are answered after a random delay within MX (capped at
    5 s), from a unicast socket: the listening socket is bound to the multicast
    group address, which cannot be a source address. The `LOCATION` in a reply
    uses the local address on the searcher's subnet.
  - ConnectionManager serves HTTP GET only, so it reports a single implicit
    connection `0`, and `GetProtocolInfo` lists the source formats the scanner
    records.
  - The browse tree as built: `0` holds `albums` (A–Z), `recent` (recently
    added, 100 at most), `artists` (track artists → every album they appear on),
    `albumartists` (→ their own albums and compilations), `genres` → albums,
    `decades` (`d:1990`, decades without albums are left out) → albums,
    `folders` (`f:<rootId>/<dir>` → sub-folders, then tracks), `playlists`
    (`pl:<id>`, class `playlistContainer`, by name) and `played` (recently
    played albums, 100 at most). Albums (`al:`) hold tracks (`t:`). An album's
    parent is always `albums` and a track's is its album (or its folder when
    listed there), whichever path led to it. A playlist can hold the same track
    twice, so its entries have their own IDs, `pl:<id>/<position>`, with `refID`
    pointing at the track (`t:`).
  - Children come in a fixed order; `SortCriteria` is ignored and `SortCaps` is
    empty. A response holds at most 500 objects, with `TotalMatches` giving the
    full count, so clients page with `StartingIndex`. `Filter` is ignored and
    all properties are returned.
  - Track resources link to `/stream/{id}` and album art to `/art/{id}?size=600`
    (JPEG, so `JPEG_SM`), on the address and port the client connected to. MIME
    parameters (such as `codecs=opus`) are dropped from `protocolInfo`.
  - `Search` parses the full SearchCriteria grammar (`and` binds tighter than
    `or`; malformed criteria get 708) and supports `dc:title`, `dc:creator`,
    `upnp:artist`, `upnp:album` and `upnp:class`, which is what
    `GetSearchCapabilities` reports. Candidates come from the full-text index,
    looked up with each value the criteria compare with `contains` or `=`; every
    candidate is then checked against the whole expression, ignoring case and
    diacritics. Criteria with no such value (for example "every album") match
    nothing, since clients list everything by browsing, and the search always
    covers the whole library, whatever the `ContainerID` (an unknown one gets
    710). Results list artists, then albums, then tracks, each in relevance
    order.
  - Eventing (GENA): `SUBSCRIBE` (new, or a renewal by `SID`) and `UNSUBSCRIBE`
    on both services, with timeouts capped at 30 minutes and at most 64
    subscriptions. The initial event carries every evented variable
    (`SystemUpdateID` and an empty `ContainerUpdateIDs`; `SourceProtocolInfo`,
    `SinkProtocolInfo` and `CurrentConnectionIDs`). `SystemUpdateID` is checked
    every 2 s, which also keeps its events within the spec's 0.5 Hz limit, and
    subscribers are notified when a scan changes it. Callback URLs must be HTTP
    URLs on the subscriber's own IP address, so a subscription cannot aim event
    messages at another host.
  - Tested with the WiiM Home app (iOS), VLC on iOS and VLC on macOS: all three
    find the server, browse it, show album art and play from it (the WiiM Home
    app plays on the WiiM, which streams from Brassy). The WiiM Home app appears
    to list a server only once it has content. None of them used `Search` or
    subscribed to events; both are covered by tests only.

### HTTP stream requirements (shared by all protocols)

- `GET`/`HEAD /stream/{trackID}` handles `Range` requests and returns `206`,
  `Accept-Ranges: bytes` and the exact `Content-Length`.
- Use a correct `Content-Type`: `audio/flac`, `audio/mpeg`, `audio/mp4`,
  `audio/wav`, `audio/x-aiff`, `audio/ogg`.
- DLNA headers when the request asks for them:
  - `transferMode.dlna.org: Streaming`
  - `contentFeatures.dlna.org: DLNA.ORG_OP=01;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=0170000000000000…`
    (`OP=01` means byte seek is supported. For transcoded streams use `OP=00`
    and `CI=1`.)
- Transcoded streams have an unknown length. Use chunked encoding, or estimate
  the length for renderers that need `Content-Length` (configured per device
  profile).

---

## 2. Slimproto (Squeezebox protocol), milestone M6

This is the protocol Squeezebox-compatible players speak to their server. The
binary protocol is documented publicly on the community wiki ("SlimProto TCP
protocol"). **Implement it from that documentation and from observed wire
traffic only. Don't read any GPL implementation (server or player) while doing
so.**

- **Discovery:** players broadcast on UDP 3483 and the server answers. Players
  can also be pointed at the server IP manually.
- **Control:** a TCP connection on port 3483 that the player opens.
  - Player → server: `HELO` (device ID, MAC, capabilities such as
    `Model=…,MaxSampleRate=…,flc,pcm,mp3…`), `STAT` (heartbeat and stream
    events: `STMs` start, `STMd` decoder ready meaning "send next", `STMu`
    underrun or end, `STMt` timer), `BYE!`, `META` and `RESP`.
  - Server → player: `strm` (start, pause, unpause, stop, flush, skip, and
    status requests; carries the format, the HTTP request line and the server IP
    and port), `audg` (volume gain), `aude` (outputs enable), `setd` (player
    name), `vers`.
- **Audio:** the player makes an HTTP GET to our `/stream/{id}` endpoint, which
  is the same stream service.
- **Gapless:** when the player sends `STMd`, the decoder is ready, so we send
  `strm` for the next track.
- **Sync (multi-room):** this comes later. It uses the jiffies and timestamps in
  `STAT` and timed `strm` unpause. We start with single-player playback only.

### The driver (`internal/player/slimproto`)

On by default; turn it off with `slimproto.enabled: false` or
`brassyd --no-slimproto`. Brassy answers discovery and accepts players on UDP
and TCP 3483.

- **Identity:** each player is a device `slimproto:<mac>`, named after its
  model. A player at the same IP address as an online UPnP renderer is linked to
  it as its _twin_ (both keep the link in their settings) and takes the
  renderer's name. Lists show one entry per physical player: the preferred
  driver (Slimproto by default) when it is online, else the other, but only once
  the preferred one has been offline for 8 s, or, if it has not been seen since
  Brassy started, once Brassy has been running for 45 s. A Squeezelite player
  reconnects at its own pace after a restart: a WiiM Pro Plus's connected 20 to
  28 s after Brassy started, while its UPnP renderer was found within a few
  seconds. Until then, a web page would switch to the UPnP twin and show its
  session instead. The Devices page switches between them, moving a queue in
  progress along.
- **Formats:** from the `HELO` codec list: FLAC, MP3, Ogg, WAV and AIFF. Raw AAC
  (ADTS, `.aac`) files are not scanned, so AAC reaches players only in M4A. M4A
  files go only to players that list their codec: AAC as `a` with the sample
  size field set to `5` (an MP4 container), and ALAC as `l`. A WiiM Pro Plus
  lists both (`alc`, `aac`) and plays them. The player reads the MP4 index
  (`moov`) as the stream comes in, so a file that keeps it after the audio
  starts with a head rebuilt by `internal/mp4seek` (see seeking), as if it had
  been seeked to 0.
- **Starting:** `strm q`, then `strm s` with the `/stream` request. A start is
  sent again 2 s after it was last sent (up to 15 times) until the player
  acknowledges it with `STMc` or `STMs`, because a WiiM ignores the first one
  after connecting.
- **WAV and AIFF:** always sent as raw PCM, from the start too.
  `internal/pcmseek` reads the header, and `strm s` gives the sample size, rate,
  channels and byte order in place of `????`, with
  `Range: bytes=<data start>-<data end>`, so the stream holds only the samples:
  no header and no chunks after the sound data, such as an AIFF's `ID3 ` tags. A
  WiiM given a whole file with `????` underruns at once (`STMo`), reports the
  track decoded (`STMd`) after about a second of it and moves on. Rates above 96
  kHz use the codes after `9` (`:` 88.2k, `;` 176.4k, `<` 192k, `=` 352.8k, `>`
  384k). Files the fields can't describe (floating point, unsigned 8-bit, more
  than two channels) are sent whole with `????`. On a WiiM Pro Plus, WAV and
  AIFF play this way, seeking included.
- **Gapless:** the next track is sent once the current one is fully decoded
  (`STMd`) and becomes current at the next `STMs`. A short next track can be
  decoded before it starts; its `STMd` is carried over, so the track after it is
  sent at once.
- **Seeking and resuming at a position:** the stream is restarted with an HTTP
  `Range` request. For FLAC (also inside zip archives) `internal/flacseek` finds
  the exact frame with a binary search over the frame headers, and the position
  counts from that frame's time. For WAV and AIFF `internal/pcmseek` finds the
  sample frame, and the range starts there. For Ogg Vorbis `internal/oggseek`
  finds the page by binary search over the pages' granule positions; a Vorbis
  decoder needs the three header packets first, so the request is
  `/stream/{id}?…&head=<header length>&from=<page offset>` without a `Range`,
  and Brassy sends the header pages followed by the pages from there. The
  position counts from the end of the page before, which is up to a page (about
  0.2 s) before the target. For M4A, whose frames are found through the index,
  `internal/mp4seek` finds the sample (an AAC or ALAC frame) at the position
  from the `stts` table; the request is `/stream/{id}?…&mp4sample=<n>`, and
  Brassy sends the `ftyp` box, a `moov` whose sample tables (`stts`, `stsz`,
  `stsc`, `stco`/`co64`) start at that sample with the chunk offsets moved to
  match, an `mdat` header, and the file's audio from that sample to the end of
  its `mdat`. The edit list and the sample-group tables are left out, and the
  durations are cut to what is left. Fragmented files and files with more than
  one track restart from the beginning. MP3 uses an offset estimated from the
  file size, which its decoder resyncs from. Other Ogg streams (Opus, Ogg FLAC),
  and WAV or AIFF sent whole, restart from the beginning, since bytes from their
  middle decode as noise or not at all. On a WiiM Pro Plus, AIFF, M4A (AAC and
  ALAC, with its `moov` before or after the audio) and Ogg Vorbis seek this way,
  and play on cleanly from the position.
- **Position:** the frame's start time plus the elapsed time in `STAT`. The
  first report after `STMr` is ignored, since its elapsed time can include the
  pause.
- **Volume:** `audg` on a 50 dB scale; 100 is unity gain. The player does not
  keep it, so Brassy saves each player's last volume (`settings.volume`) and
  sends it when the player connects. A new player gets full volume, so the
  stream stays bit-perfect until Brassy's volume is turned down, and the WiiM's
  own volume sets the level.
- **ReplayGain:** sent in the replay gain field of each `strm s` (bytes 14–17,
  16.16 fixed point, 0 for none), which the player applies on top of the `audg`
  volume from the moment that track starts playing, so the level changes exactly
  at a gapless transition. A WiiM Pro Plus honours the field: identical tracks
  tagged 12 dB apart play at audibly different levels across gapless switches.
- **Track info for the player's app:** a WiiM only registers once the server
  answers `serverstatus` on the command line (TCP 9090), and then asks what
  plays over JSON-RPC (`slim.request` on `/jsonrpc.js`) on the HTTP port from
  the discovery `JSON` field, which is Brassy's own. Brassy answers from the
  driver's state: `status` (state, position, volume and the playing track as a
  one-entry `playlist_loop` with title, artist, album, duration, `coverid` and
  `artwork_url`), plus `time ?`, `mode ?`, `mixer volume ?`, `power ?`,
  `playlist repeat ?` and `playlist shuffle ?`; other command-line requests are
  echoed with no results. The modes, queue length and index come from the
  player's session. The buttons of the player's app drive that session:
  `button fwd` and `button rew` (Next and Previous), `playlist index +1|-1|N`,
  `pause [0|1]`, `play`, `time N` (seek, also `+N` and `-N`),
  `playlist repeat 0|1|2` (off, track, all), `playlist shuffle 0|1`, and
  `mixer volume N` (also `+N` and `-N`) and `mixer muting [0|1]`, which set the
  session's volume and so the `audg` gain, and `power 0`, which pauses. A WiiM
  sends its own volume when it connects, which becomes Brassy's volume. Whether
  a WiiM also applies that volume itself, which would lower it twice, is not
  known yet (to verify). `stop` and `power 1` are ignored, since a WiiM sends
  them when it is pointed at the server. Covers are served at
  `/music/{artworkId}-{version}/cover.jpg` (`cover_WxH.jpg` resizes); the WiiM
  Home app fetches them itself. If port 9090 is taken (by a Lyrion Music Server,
  for example), Brassy logs a warning and players play without track info.
- **Shutdown** closes player connections at once.
- **Other inputs (WiiM):** the Squeezelite client of a WiiM keeps reporting our
  stream as playing after Spotify Connect or another input takes the WiiM, and
  its elapsed time counts on, though nothing of it is heard. For a player whose
  `HELO` model matches WiiM or LinkPlay, the driver reads the input mode from
  the LinkPlay API (`getPlayerStatus`) every 5 s while it has a stream of ours,
  from 10 s after the stream was sent, since the WiiM still reports the other
  input for a few seconds after ours starts. A mode of another source (see
  `OtherSource`) makes the driver report the player stopped and detached, so the
  session detaches, and it sends no next stream, which would take the WiiM back.
  A start of ours ends it: the WiiM switches to Squeezelite by itself when it
  gets one. The client also drops off and reconnects while Spotify plays, then
  reports playing as after a restart; so a WiiM's leftover playback is reported
  only once its input mode has been read and is not another source, and
  otherwise as detached. A read that fails is tried again 5 s later, not on each
  of the client's reports.
- **Restarts:** a player plays on from its buffer while Brassy is down, but the
  stream it was fetching was cut. When it reconnects still playing (buffered
  output and an elapsed time that moves across two reports), the driver reports
  it playing with no URI, and the restored session loads its current entry again
  at that position (or at the persisted one, if the elapsed time is more than 5
  s behind it). It does so only if the session was playing when the player went
  away, offline, replaced by its own new connection or because Brassy stopped
  (`session.playing`), and only on that return: a WiiM reports playing after it
  reconnects even when it had been paused, or when Spotify plays on it. An
  elapsed time past the end of the entry is ignored: a WiiM left idle at the end
  of its queue can report one. The driver does not restart the player. The
  stream handler records how far each stream got (track, end offset, finished or
  not) for the player at that address, also when shutdown cuts it off. If the
  last stream was cut, `flacseek.FrameBefore` finds the frame the cut came in,
  and the rest of the track from there is sent as the next stream when the cut
  one is decoded, with no gap. If it was sent whole, the playing track is simply
  taken over and the next one follows gaplessly. The player's own counters are
  not used: between a cut stream and its continuation, its elapsed time and
  bytes received describe different streams. It falls back to a restart (a short
  gap) when the last stream was for another track, when the cut is not ahead of
  what plays, or for other formats. A player that reports no buffer sizes in
  `STAT` (a WiiM Pro Plus) is not continued: it goes silent as soon as its
  stream is cut, while it reports playing on with an elapsed time that counts
  the silence. The driver reports its playback at position 0, so the session
  uses its saved position, where the sound stopped, and the track starts again
  there at once.

### Observed on a WiiM Pro Plus (firmware 4.8.827634)

Seen with `cmd/slimprobe`, a development tool that answers discovery, accepts
players on TCP 3483 and logs their messages. Enable the player in the WiiM Home
app under Device Settings → Squeezelite, then pick the server from the list.

| Item                                | Observed                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| ----------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Discovery                           | The WiiM broadcasts a bare `e` (no TLV requests) on UDP 3483 about every 300 ms while it searches. It connects even when the reply is a bare `E`; the reply can carry `NAME`, `IPAD`, `JSON`, `VERS` and `UUID` TLVs (4-byte tag, 1-byte length, value). It did not use the `JSON` HTTP port.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| Reconnects                          | When the server restarts, the WiiM reconnects within about a second without searching again.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| `HELO`                              | 223 bytes: device ID 12, revision 0, the MAC, a zero UUID, then `Model=squeezelite,AccuratePlayPoints=1,HasDigitalOut=1,HasPolarityInversion=1,Balance=1,Firmware=v1.9.9-1432,ModelName=WiiM Player,MaxSampleRate=192000,alc,aac,ogg,ogf,flc,aif,pcm,mp3,wma`. Players are identified by MAC, since the UUID is zero.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| `STAT`                              | 53 bytes, laid out as documented (event, buffer and output sizes and fullness, bytes received, signal 65535, jiffies, elapsed seconds and milliseconds, the echoed `strm t` timestamp). Sent every second while playing.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| Playback                            | `strm s` with an HTTP request for `/stream/{id}` (a FLAC stored in a zip archive): `STMf`, `STMc`, then `STMs` 1.9 s after the command.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| Pause and resume                    | `strm p` confirmed by `STMp` in 7 ms, `strm u` by `STMr` in 17 ms. Right after resuming, elapsed time includes the pause for one report, then is corrected.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| Gapless                             | `STMd` came when the whole track was decoded, about 20 s before its end (the output buffer holds about 40 s of 44.1 kHz audio). The next `strm s` sent at once started without an underrun, exactly at the end of the first track. `STMu` marks the end of the last track. Heard as seamless, through Brassy's queue and web UI.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `strm s` right after connecting     | **Ignored.** A `strm s` sent within milliseconds of the `HELO` got no reply at all (no `STMf`, no HTTP request), while `strm q`, `strm f` and `strm t` were answered. The same command sent again 15 s later started playback at once (`STMf`, `STMc`, `STMs` 1.3 s later). This held after a cold boot with no other source active, so the driver must wait after a connection, or resend `strm s` until `STMc` or `STMs` arrives. The shortest safe delay is not measured yet.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `STAT` buffer fields, and a restart | **No buffer levels, and silence once the stream is cut.** Every `STMt` has a stream buffer size and output buffer size of 0, a stream buffer fullness of 0xFFFFFFFF and an output fullness that never changes; the bytes received and the elapsed time are real. When Brassy stopped during a FLAC stream, the WiiM went silent at once instead of playing out its buffer, yet reconnected reporting playing, its elapsed time counting on through the silence, with no `STMd` or `STMu`. A continuation sent later was taken after an `STMf`, as a fresh start, not appended.                                                                                                                                                                                                                                                                                                                                                                                                                              |
| Seeking                             | **Works.** `strm s` with `Range: bytes=N-` from a FLAC frame boundary starts there; playback resumed 0.2 s after the command. Restarting at an offset estimated from the size landed 7 s early on a variable-bitrate FLAC, hence the exact frame search.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| Command line and JSON-RPC           | **Needed for track info.** With the reply to discovery carrying `JSON`, the WiiM opens TCP 9090 and sends `serverstatus` before its `HELO`; unanswered, it still connects but its app does not list the server. Once answered, it calls `/jsonrpc.js` on the `JSON` port with `GET` requests that carry a body: `mixer volume <its volume>`, `power 1`, `stop` and `mixer volume ?` on connecting, then `status 0 1 tags:acdeIlKsT`, `time ?`, `playlist repeat ?` and `playlist shuffle ?` every 5 s. The WiiM Home app showed the title and artist from `playlist_loop`, and the app (not the WiiM) fetched `artwork_url` from the server. Polls run on a fixed 5 s timer and are not repeated after the WiiM's own commands or when a stream starts: after Next, the WiiM's own `getMetaInfo` changed 3.3 s and 5.1 s later, so the app shows a new track up to about 5 s late. With a queue, the WiiM also asks for `status <playlist_cur_index> 1`. Its app sends `button fwd`, `button rew`, `pause 0 | 1`, `time N`, `mixer volume N`, `playlist repeat 0 | 1   | 2`and`playlist shuffle 0 | 1`, the last two always as a pair. |
| `audg`                              | **Applied.** Raising the new-style gain from 0.15 to 0.5 and back was clearly audible, independently of the WiiM's own volume.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| Another input takes over            | **Not reported.** With Spotify Connect playing on the WiiM (LinkPlay `mode` 31), its Squeezelite client went on sending `STMt` with an elapsed time that counted on, and no `STMp`, `STMu` or anything else, though only Spotify was heard. Paused from Spotify, the WiiM stayed in mode 31, silent.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| Taking it back                      | A new `strm s` for the current entry was enough: the WiiM switched to mode 34 (Squeezelite) within 2 s and played it, also with Spotify Connect paused in mode 31. `setPlayerCmd:switchmode:wifi` beforehand, with Spotify paused, answered `OK` and changed nothing. With Spotify playing, none of the LinkPlay commands tried released it either (see [the known limitation](#known-limitation-spotify-connect-stays-connected-after-brassy-takes-the-wiim-back)).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| `strm s` replay gain                | Works on a WiiM Pro Plus: identical tracks tagged 12 dB apart play at different levels across gapless switches. Brassy's ReplayGain uses this field rather than `audg`, since `audg` takes effect at once rather than when the next track starts.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |

## 3. OpenSubsonic API, milestone M7

Spec: https://opensubsonic.netlify.app (an open spec). The API is served under
`/rest/` (with or without the `.view` suffix), over GET or POST, and is off by
default. Turn it on with `subsonic.enabled: true`. With `auth.enabled: true`,
apps log in with a Brassy account and one of its app passwords, or with an API
token as `apiKey` (see [AUTH.md](AUTH.md#opensubsonic)). Otherwise set
`subsonic.username` and `subsonic.password`, or `subsonic.api_key`, or both:
Brassy will not start with the API on, logins off and no credentials.

**Implemented endpoints** (API version 1.16.1, `openSubsonic: true`, server type
`brassy`):

| Group         | Endpoints                                                                                                           |
| ------------- | ------------------------------------------------------------------------------------------------------------------- |
| System        | `ping`, `getLicense`, `getOpenSubsonicExtensions`, `getUser`, `getScanStatus`, `startScan`                          |
| Browsing      | `getMusicFolders`, `getIndexes`, `getMusicDirectory`, `getArtists`, `getArtist`, `getAlbum`, `getSong`, `getGenres` |
| Lists         | `getAlbumList`, `getAlbumList2` (every type), `getRandomSongs`, `getSongsByGenre`, `getStarred`, `getStarred2`      |
| Search        | `search2`, `search3`                                                                                                |
| Playlists     | `getPlaylists`, `getPlaylist`, `createPlaylist`, `updatePlaylist`, `deletePlaylist`                                 |
| Media         | `stream`, `download`, `getCoverArt`                                                                                 |
| Annotation    | `star`, `unstar`, `setRating`, `scrobble`                                                                           |
| Empty answers | `getArtistInfo(2)`, `getAlbumInfo(2)`, `getTopSongs`, `getSimilarSongs(2)`, `getNowPlaying`                         |

Other endpoints answer `404` with error code 0.

- **Auth:** with logins off, one account from the config; with `auth.enabled`, a
  Brassy account with one of its app passwords, or an API token as `apiKey`.
  Clients can log in with `u` plus `p` (plain or `enc:` hex), with `u` plus a
  token and salt (`t` = md5(password + `s`)), or with `apiKey` (the
  `apiKeyAuthentication` extension, version 1). Sending `apiKey` together with
  `u`, `p`, `t` or `s` is error 43, and a wrong key is error 44.
  `getOpenSubsonicExtensions` needs no credentials, so apps can read it before
  logging in. Stars, ratings, plays and playlists are shared by all accounts.
- **Extensions:** `apiKeyAuthentication` and `formPost` (parameters in a
  form-encoded POST body).
- **Responses:** XML by default, JSON with `f=json`, JSONP with
  `f=jsonp&callback=…`. Errors use the standard codes (10 missing parameter, 40
  wrong credentials, 50 read-only playlist, 70 not found) with HTTP 200, except
  for unknown endpoints.
- **IDs** are prefixed strings: `ar-` artists, `al-` albums, `tr-` songs, `pl-`
  playlists and `co-` artwork. A `co-` ID ends in `-` and the image version
  (`co-8-abc123def456`), so clients that cache by ID refetch a changed image.
  `getCoverArt` also accepts song, album, artist and playlist IDs.
- **Folder browsing** (`getIndexes`, `getMusicDirectory`) follows the tags
  rather than the file system: the index lists album artists, an artist's
  directory holds their albums, and an album's directory holds its songs.
- **Search:** an empty `query` (or `""`) lists everything, which apps use to
  sync the library: album artists by name, albums by title and songs in album
  order, each paged with its own count and offset.
- **Streaming:** `stream` and `download` serve the original file with Range
  support. `format`, `maxBitRate` and `timeOffset` are ignored until transcoding
  exists (M5), so apps get the original format and read it from `Content-Type`.
- **Stars, ratings and plays** are stored for songs, albums and artists.
  `scrobble` with `submission=false` (now playing) is accepted and ignored;
  plays are recorded in the same history as plays on players, so they show up in
  recently played albums and are sent to ListenBrainz when it is set up.
- **Music folders:** `getMusicFolders` lists the switched-on folders.
  `getIndexes`, `getArtists`, `getAlbumList(2)`, `getRandomSongs`,
  `getSongsByGenre`, `getStarred(2)` and `search2`/`search3` take a
  `musicFolderId` and then show only that folder's songs, with the albums and
  artists that have songs there; album and artist song counts, genres and plays
  are counted within it too. An unknown or switched-off folder is error 70.
  Without `musicFolderId`, every switched-on folder is included.
- **Not supported:** bookmarks and play queues, shares, podcasts, internet
  radio, lyrics and user management.
- Optional, later: `jukeboxControl` mapped onto our playback service, so a
  Subsonic app can drive the WiiM through our queue.

## 4. LinkPlay HTTP API (WiiM helper)

This API is unofficial and undocumented by the vendor, though partially
documented by the community. It runs over HTTPS with a self-signed certificate.

| Command                            | Use                                                                                                                                                                      |
| ---------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `getStatusEx`                      | Device name, firmware, UUID, network info                                                                                                                                |
| `getPlayerStatus`                  | Mode or source, status, volume, current position                                                                                                                         |
| `setPlayerCmd:vol:<0-100>`         | Volume, as a fallback when RenderingControl misbehaves                                                                                                                   |
| `setPlayerCmd:switchmode:<source>` | Not used: it did not release Spotify Connect when tried (see [the known limitation](#known-limitation-spotify-connect-stays-connected-after-brassy-takes-the-wiim-back)) |

It is used only to enrich UPnP devices that we detect as WiiM or LinkPlay (by
manufacturer string or model name), and to read the input mode of a Slimproto
player whose model matches (see
[the driver](#the-driver-internalplayerslimproto)). Every call must fail
gracefully.

### Known limitation: Spotify Connect stays connected after Brassy takes the WiiM back

Observed on a WiiM Pro Plus (firmware 4.8.827634): after Spotify took over the
WiiM and Brassy took it back (pressing play in Brassy loads our stream over UPnP
and the session re-attaches), our stream plays, but the Spotify app still shows
"Playing on WiiM Pro Plus", paused. The WiiM switches to the DLNA stream without
telling Spotify Connect that it left, so Spotify keeps it as its active device.

No LinkPlay command was found that releases it. Probed on a WiiM Pro Plus
(firmware `Linkplay.4.8.833841`, release 20261028), with Spotify Connect playing
(mode 31 confirmed first) and each candidate sent once; every one was a clear
failure, so it was not repeated:

| Candidate                                         | `getPlayerStatus` at +0.5 s, +2 s, +5 s                          | Spotify app afterwards                  | Result                                      |
| ------------------------------------------------- | ---------------------------------------------------------------- | --------------------------------------- | ------------------------------------------- |
| `setPlayerCmd:switchmode:wifi`                    | mode 31, playing, all three reads                                | not checked; Spotify audio kept playing | no release                                  |
| `setPlayerCmd:stop`                               | mode 31, status stop, all three reads                            | WiiM still active, paused               | stops the audio, no release                 |
| UPnP AVTransport `Stop` (answered `StopResponse`) | mode 31, playing, all three reads                                | not checked                             | no effect                                   |
| `switchmode:line-in`, then `switchmode:wifi`      | mode 40 after 1 s; back to mode 31 with status stop after `wifi` | WiiM still active, paused               | leaves and re-enters the source, no release |

Baseline on the same firmware, play pressed in Brassy with Spotify playing: over
Slimproto the mode went 31 to 34 and over UPnP 31 to 2, sound after about 2 s
both ways, and the Spotify app still showed the WiiM as active, paused. Over
UPnP there was no burst of Spotify audio.

Not tried, so **to verify**: the candidates with Spotify paused first, AirPlay,
TIDAL Connect and other firmware. Brassy therefore sends nothing before it takes
a WiiM back; the roadmap lists the idea under "Not planned".

## 5. Spotify Soloist (desktop app)

[Soloist](https://github.com/spotify/soloist) is Spotify's own headless Spotify
Connect receiver. It plays to the sound output of the machine it runs on and has
a local WebSocket API. The desktop app talks to it through
`desktop/internal/soloist`; Brassy itself has no Spotify code. Soloist is a
closed binary that the user installs: the app never bundles or downloads it.

Everything below follows Spotify's
[WebSocket reference](https://developer.spotify.com/documentation/soloist/reference/websocket-api)
and was seen with Soloist 2.0.0.1 on macOS, launched by the app. What Soloist
logs is undocumented, so the parts read from its log stay **to verify** on later
releases.

- **Launching:** `-n` (device name) is required. Before each launch the app runs
  `soloist setup-api-key --data-dir <dir>` with the API key and a newline on
  stdin, so the key is never on a command line, where other local users could
  see it with `ps`. The command is listed in the 2.0.0.1 binary's `--help`
  ("Read an API key from stdin, save it and exit"; one nonempty line without
  spaces, at most 4096 characters), not on the website yet, so **to verify**
  that later builds keep it. `-k` would override the stored key for one run; the
  app doesn't use it. A build without `setup-api-key` is an error ("download a
  newer one"), with no fallback to `-k`. The app also passes `-D` (data dir),
  `-C` (cache dir), `-v` and `-w 127.0.0.1:0`, and `-i` (initial volume, 0–100)
  with the last volume the launched Soloist reported (`volume_changed` or
  `playback_state`), since without it Soloist starts at the system's volume and
  keeps none between runs (`-i` seen working in Soloist 2.0.0.1, with the volume
  set from the app or the Spotify app). With port 0, Soloist writes its address
  and port to `ws.addr` and `ws.port` in the data dir and removes them on
  shutdown. Exit code 10 means the build has expired (builds expire 90 days
  after they are built); 1 covers other failures, such as a data dir already in
  use.
- **No security:** the WebSocket has no authentication, no Origin check and no
  TLS. Anyone who can reach its address can control the receiver.
- **Frames:** JSON text frames. A command is
  `{"type":"command","command":"<name>", …}` with its parameters at the top
  level. An event is `{"type":"<event>", …}`, also with its fields at the top
  level.
- **Commands used:** `get_auth_state` on connect; `get_state` and `get_queue`
  (`limit` 10) once `auth_state` reports a sign-in, since both are refused
  before one ("command requires authentication"), `get_queue` answered with a
  `queue_changed` and no `command_result`; `play` (optional `uri`), `pause`,
  `skip_next`, `skip_prev`, `seek` (`position_ms`), `set_volume` (`volume`,
  0–100), `set_shuffle`, `set_repeat_context` and `set_repeat_track`
  (`enabled`), `add_to_queue` (`uri`), `activate` and `deactivate`. An accepted
  command gets a `command_result`; the state change follows as events.
- **Events applied to the app's snapshot:** `auth_state` (`logged_in`,
  `is_active`, `device_name`), `device_changed`, `playback_state` (the full
  snapshot), `track_changed`, `playback_changed` (`status`: `idle`, `playing`,
  `paused` or `buffering`), `volume_changed`, `options_changed` (`shuffle`,
  `repeat`: `off`, `context` or `track`), `position_sync` and `queue_changed`
  (`previous[]` and `upcoming[]` of `{uid, source, item}`, where `source` is
  `context`, `queue` or `autoplay`; the app keeps the items of `upcoming`, the
  next first, and skips entries without one). A broadcast `queue_changed` holds
  at most 10 entries.
- **Position:** an anchor, `position_ms` at `timestamp_ms` (Unix ms on Soloist's
  clock) moving at `speed`. The app extrapolates from it, so a Soloist on
  another host needs a synced clock. A restarted Soloist restores the paused
  track at `position_ms` 0, and still reports 0 once it is made active. It
  reports the real position only when playback starts (seen in Soloist 2.0.0.1).
  Until then, the page shows the account's position for that track.
- **Context:** a `context_changed` (and a `playback_state`, to verify) carries
  `context`, an entity with the `uri` of the album or playlist that plays and,
  to verify, `decorations` with its name and cover. The app keeps the URI, name
  and cover; a `context_changed` without a `uri`, and a sign-out, clear it.
- **Ignored:** `command_result`. An `error` (`message`) is logged; the
  connection stays open after one. Frames of unknown types are logged at debug
  level, and so are whole `playback_state`, `track_changed`, `queue_changed` and
  `context_changed` frames.
- **Metadata:** tracks carry `uri` and `decorations`: `identity.name`,
  `visual_identity.cover[]` (`url`, `size`), `parent.entity` (the album),
  `creators[]` (the artists) and `playback.duration_ms`.
- **Stream format, from the log:** no frame and no Web API field says what
  quality plays. With `-v`, Soloist logs each stream it opens as indented lines
  after its own timestamp and thread header: `codec: flac` (or `vorbis`),
  `bitrate: 700000 bits/s`, `sample rate: 44100 Hz` and
  `sample format: 32-bit-float-pcm`, each line ending in a terminal colour reset
  (`ESC[0m`), which the app strips. Just before the block, a line names the
  track the stream is for:
  `timeline_conductor: spotify:track:<id> no playable video`. The app reads a
  launched Soloist's output for these lines, and only a block with the codec,
  bitrate and sample rate sets the snapshot's `format`; other lines change
  nothing. For gapless playback, Soloist opens the next track's stream about 3 s
  before the current track ends, so a block naming another track than the
  playing one waits, and becomes the format when that track starts. A track
  change keeps a format that names the new track. A format that names no track
  is kept only if it came within 3 s before, since a skip's stream is logged in
  the same second as its `track_changed`, in either order. Any other format is
  cleared. Nothing loaded and a sign-out clear it too. The format, or its
  clearing, carries over to the next connection to the same process, such as a
  redial, and a block logged while none is open goes to the next one; a
  relaunched Soloist starts without one. A connected Soloist's log is out of
  reach, so it has no format. The log text is undocumented, seen in Soloist
  2.0.0.1 with Lossless on and off (Very High logs `codec: vorbis`,
  `bitrate: 320000 bits/s`) and across a gapless track change in both codecs,
  and is **to verify** on later releases.
- **Setting the quality:** no Soloist flag or command and no Web API field sets
  the streaming quality (Spotify's docs as of 2026-12). Soloist follows the
  quality set for it in the Spotify app, as its log shows (seen in Soloist
  2.0.0.1).

### Device names from the LAN

For some Spotify Connect receivers, the Web API's `/me/player/devices` and
`/me/player` send the device's id, a hex string, as its `name`, while the
Spotify app shows its real name. It is a known Web API bug (reported for Amazon
Echo devices on Spotify's developer forum) and comes and goes: the real name can
show after the Spotify app takes playback, and the id again later. The desktop
app asks the receiver itself:

- **When:** a name of at least 32 characters, all hex digits (either case), is
  taken as an id. `GET /desktop/spotify/state` replaces such names, in
  `devices[].name` and `player.device.name`, with the names found so far, after
  the Soloist check, which compares Spotify's own names. An id not found yet
  starts a lookup in the background, unless one runs or the last started within
  two minutes; the state never waits for it, and the name shows on a later poll.
  Names found are kept while the app runs, and each lookup replaces the ones it
  finds again.
- **Browse:** mDNS for `_spotify-connect._tcp.local`, over IPv4, asking for
  unicast answers, for 3 s. Each receiver with an IPv4 address and a port is
  kept, with its `CPath` TXT field (`/` when missing).
- **getInfo:** `GET http://<address>:<port><CPath>?action=getInfo`, only to the
  address the browse returned, without following redirects, with a 2 s timeout
  and the answer capped at 64 KiB. A receiver that fails, or answers with an
  error or bad JSON, is skipped.
- **Match and name:** the receiver's `deviceID`, lowercased, matches a Web API
  name, lowercased (the Web API `id` isn't used). The name is `remoteName` when
  not empty, or else the first entry of `aliases[]` whose `isGroup` isn't
  `"true"` and whose `name` isn't empty; a name that is itself id-like is passed
  over. With neither, the receiver is skipped, and a later lookup tries again.

Seen on a WiiM Pro Plus (December 2026): `CPath=/zc`, `deviceID` equal to the
hex name the Web API sends, an empty `remoteName`, and `aliases` holding the
name shown in the Spotify app with `isGroup` `"false"`. Other receivers are **to
verify**.

---

## Transcoding and device profiles

**Planned for M5, not built yet.** Brassy streams original bytes only, and
`/stream` answers `501` for any `fmt` other than `raw`. The design:

```yaml
# built-in profile, overridable in config
profiles:
  wiim-pro:
    match: { manufacturer: "Linkplay|WiiM", model: "WiiM Pro" }
    direct: [flac, mp3, aac, alac, wav, aiff, ogg]   # intersected with GetProtocolInfo sink list
    max_sample_rate: 192000
    max_bit_depth: 24
    transcode:
      default: { codec: flac, compression: 0 }        # lossless, low CPU
    needs_content_length: false
```

The decision for each track is:

1. If the codec is in `direct` (and in the sink list) and the sample rate and
   bit depth are within limits, **stream the original bytes**. This is the
   bit-perfect path.
2. Otherwise run:

   ```sh
   ffmpeg -i <file> -map 0:a -c:a flac -compression_level 0 [-ar 192000|176400] -f flac -
   ```

   Resample to a rate that is an integer multiple of the source family:
   44.1k-family sources go to 176.4k, and 48k-family sources go to 192k.

3. ffmpeg is optional. Without it, unsupported files are flagged in the UI and
   skipped in queues.

## Ports summary

| Port                    | Proto        | Purpose                                                                                                                                                   |
| ----------------------- | ------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 8080/tcp (configurable) | HTTP         | Web UI, REST, WebSocket, `/stream`, `/art`, UPnP descriptions, control and events, OpenSubsonic at `/rest`                                                |
| 1900/udp                | SSDP         | Discovery (multicast)                                                                                                                                     |
| 3483/tcp + udp          | Slimproto    | Squeezebox players (M6)                                                                                                                                   |
| 9090/tcp                | Command line | Squeezebox server command line, with Slimproto; a WiiM needs it to show track info. JSON-RPC (`/jsonrpc.js`) and covers (`/music/…`) are on the HTTP port |

SSDP and Slimproto discovery need multicast and broadcast, so a container needs
the host network ([details](TROUBLESHOOTING.md#no-players-in-the-device-menu)).
