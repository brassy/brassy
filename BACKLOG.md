# Backlog

Ideas and follow-up work not yet scheduled. Not a roadmap or a commitment: the
milestones are in [docs/ROADMAP.md](docs/ROADMAP.md).

Actionable items are checkboxes: `- [ ] **Title** — why it matters`. Delete one
when it lands; what shipped belongs in CHANGELOG.md and the docs. Keep any
decision it records as a plain bullet: plain bullets are context or decisions,
not work. An idea that needs more than a paragraph gets its own file in
[backlogs/](backlogs/) and a one-line item here linking to it.

## Next

## Later

- [ ] **Build Brassy.app in the release workflow** — the app is built and
      uploaded by hand, ad-hoc signed and arm64 only. It needs a macOS job, and
      a Developer ID certificate and notarization so macOS opens it without a
      warning.
- [ ] **Choose an album's format** — an album stored in several formats plays in
      the best one; a picker on its page would play another without going
      through Folders.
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
- **Faster Slimproto seeks and skips on a WiiM** — a seek takes about 0.6 s from
  `strm q` + `strm s` to `STMs`, of which about 0.41 s is the WiiM's own wait
  before its `STMf`, the same on every seek; pause and unpause answer in under
  20 ms. Tried on a WiiM Pro Plus: a 64 KB start buffer instead of 255 KB saved
  about 70 ms, which can't be heard; sending `strm s` without the `strm q`
  breaks seeking. Worth trying again only with new information, such as a
  firmware change (2026-12-20).
