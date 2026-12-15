# Backlog

Ideas and follow-up work not yet scheduled. Not a roadmap or a commitment: the
milestones are in [docs/ROADMAP.md](docs/ROADMAP.md).

Actionable items are checkboxes: `- [ ] **Title** — why it matters`. Delete one
when it lands; what shipped belongs in CHANGELOG.md and the docs. Keep any
decision it records as a plain bullet: plain bullets are context or decisions,
not work. An idea that needs more than a paragraph gets its own file in
[backlogs/](backlogs/) and a one-line item here linking to it.

## Next

- [ ] **Cover every module in THIRD_PARTY_NOTICES.md** — `make notices` only
      lists what `./cmd/...` in the root module links, so the desktop module's
      dependencies that ship in Brassy.app (brassy/player, oggvorbis, go-mp3,
      flac, Wails and others) have no notice, and `notices-check` can't catch
      them going stale.

## Later

- [ ] **Split the functions marked `//nolint:… // to split`** — they exceed the
      template's gocognit and funlen limits: `Session.handleStatus`, `Enqueue`
      and `Remove` in playback; `walk`, `Watch`, `writeTrack` and
      `importPlaylists` in the scanner; `UpdateUser`, `putSettings`, `runUser`,
      and the library's `Albums` and `Folder`. Split each behind its existing
      tests; playback changes need checking on a WiiM.
- [ ] **Multi-room sync over Slimproto** — several players in step, as LMS does.
- [ ] **OpenHome** (Playlist, Info and Time services) — for renderers that
      support it.
- [ ] **A Chromecast sender** — to play on Cast devices.
- [ ] **Smart playlists and radio streams** — rule-based playlists, internet
      radio.
- [ ] **MusicBrainz enrichment** — optional metadata and artist images.
- [ ] **Spotify playlist visibility** — change it from the Spotify page.
  - Spotify's update call (`PUT /playlists/{id}` with `public`) answers 200 but
    leaves the flag as it was, in both directions, and a playlist made through
    the API comes out public whatever is sent (seen in December 2026 with a
    Personal-tier app); the switch was dropped from the edit dialog. Worth
    trying again if Spotify fixes it.

## Not planned

- **Release Spotify Connect when Brassy takes a WiiM back from Spotify** — the
  WiiM stays listed as connected in the Spotify app. On a WiiM Pro Plus, none of
  the LinkPlay commands tried (`switchmode`, `stop`, a line-in round trip) nor a
  UPnP `Stop` released it; see
  [PROTOCOLS.md](docs/PROTOCOLS.md#known-limitation-spotify-connect-stays-connected-after-brassy-takes-the-wiim-back).
  Worth trying again only with new information, such as a firmware change
  (2026-12-13).
