# Troubleshooting

Start with the log. Brassy logs to standard error (`journalctl -u brassyd` under
systemd, `docker logs brassyd` in a container, `/tmp/brassyd.log` with the
sample launchd agent). For more detail, restart with `--log-level debug`, or
`--log-level trace` to see every message to and from the players. Trace logs
contain your players' addresses and MAC addresses, so scrub them before sharing.

At start, Brassy logs the address it gives players
(`advertising advertise_address=…`). Most network problems come down to that
address, or to multicast not getting through.

## No players in the device menu

Brassy finds UPnP players such as a WiiM with SSDP, which uses multicast on
UDP 1900. Squeezelite players find Brassy by broadcast on UDP 3483. Both only
work within one network segment.

- **Same network:** the server and the player must be on the same LAN and
  subnet. Guest Wi-Fi, separate VLANs and "client isolation" or "AP isolation"
  settings on the router keep them apart. Some mesh Wi-Fi systems drop multicast
  between nodes.
- **Container:** run with `--network host` (`network_mode: host` in Compose).
  Port mappings (`-p 8080:8080`) are not enough, because multicast doesn't pass
  through them. Docker Desktop on macOS and Windows runs containers in a VM,
  where discovery may not reach the LAN even with the host network (to verify);
  run the binary directly instead.
- **Virtual machine:** use bridged networking, not NAT.
- **Firewall:** allow incoming UDP 1900 and 3483 and TCP 8080, 3483 and 9090 on
  the server (see the [ports](PROTOCOLS.md#ports-summary)). On Linux with `ufw`,
  for example:
  `sudo ufw allow from 192.168.1.0/24 to any port 1900,3483 proto udp` and
  `sudo ufw allow from 192.168.1.0/24 to any port 8080,3483,9090 proto tcp`,
  with your own subnet. On macOS, also check the
  [Local Network permission](#macos-local-network-permission) and any
  third-party firewall, such as Little Snitch or LuLu.
- **Discovery is blocked and can't be fixed:** add the player by URL with
  `upnp.renderers`. The URL is the player's UPnP description, which a tool such
  as Device Spy or `gssdp-discover` shows, for example
  `http://<device-ip>:49152/description.xml`. A Squeezelite player can usually
  be given the server's address by hand in its own settings.

Brassy searches for UPnP players when it starts and every 5 minutes after that
(`upnp.search_interval`). While a player it already knows is missing, it also
searches 10, 30 and 60 seconds after the start.

To tell a network problem apart from a Brassy problem, test discovery from the
server with another tool, such as `gssdp-discover` on Linux. If that finds
nothing either, the network or a firewall is the cause.

## Players are found but don't play

The player fetches each track from `http://<advertise-address>:8080/stream/…`.
If the server has more than one network interface (Ethernet and Wi-Fi, Docker
bridges, a VPN), Brassy may advertise an address the player can't reach. It
prefers Ethernet and Wi-Fi interfaces and ranks Docker, VPN and Tailscale ones
last (they are still a fallback), and it answers each player with an address on
that player's subnet where it has one.

- Check the `advertising` line at start. If it is the wrong address, set
  `advertise_address` (or `--advertise 192.168.1.10`) to the server's address on
  the players' network.
- `no advertise address; network players will not be able to stream` means
  Brassy found no private IPv4 address at all. Set `advertise_address`.
- Check that the player can reach the port:
  `curl -I http://<advertise-address>:8080/healthz` from another machine on the
  same network.
- A track that plays in the browser but not on the WiiM may be in a format the
  WiiM doesn't play. The Devices page lists the formats each player reports.
  Transcoding is not implemented yet.

## Streams or covers answer "forbidden"

With `lan_only: true` (the default), Brassy refuses streams, artwork, UPnP and
Squeezelite requests from addresses that are not loopback, private (`10.x`,
`172.16–31.x`, `192.168.x`) or link-local. Tailscale addresses (`100.64.0.0/10`)
and anything from the internet count as outside. To play through a VPN or from
outside the house, set `lan_only: false`, and turn on logins first
([AUTH.md](AUTH.md)). The web UI and `/rest` don't use this check.

## macOS Local Network permission

macOS asks before an app may talk to devices on the local network. Until it is
allowed, discovery finds nothing and players can't be reached, even though the
web UI works on `localhost`.

- The prompt appears the first time Brassy looks for players. If you clicked
  **Don't Allow**, turn it on in **System Settings → Privacy & Security → Local
  Network**.
- The permission belongs to the app that started Brassy. Run from a terminal,
  that is the terminal app (Terminal, iTerm and so on), so allow that one. Under
  launchd, it is `brassyd` itself.
- After replacing the binary with a new build, macOS may ask again or silently
  keep the old answer. If discovery stops after an upgrade, switch the entry off
  and on in Local Network, or remove it and start Brassy again.

## The library is empty or incomplete

- **Nothing at all:** check that a music folder is set (`music_dirs`, `--music`
  or Settings) and that the user Brassy runs as can read it. The systemd unit
  runs as the `brassyd` user, and the container needs the folder mounted
  (`-v /path/to/music:/music:ro`).
- **A folder shows "Not found":** Brassy can't see it, for example because a
  drive or share isn't mounted, or a folder given with `--music` or `music_dirs`
  doesn't exist (the log says `music folder not found`). Its tracks and imported
  playlists are kept. Once it is back, Brassy notices within about 30 seconds
  and scans it. The log says `music folder is back; scanning it`.
- **Some files are missing:** Settings lists, for admins, the files the last
  scan couldn't read. Files in other formats, such as DSF, DFF, APE and WavPack,
  are not scanned yet.
- **Changes on a network share don't show up:** shares often don't report
  changes to the watcher. Use **Rescan** in Settings, or shorten
  `scan.interval`.
- **Albums are split or merged wrongly:** this almost always comes from the
  tags. See the grouping rules in [DATA_MODEL.md](DATA_MODEL.md) and the tag
  tips in [FLAC_TIPS.md](FLAC_TIPS.md); `scan.split_albums_by_folder` and
  `scan.artist_separators` cover some common cases.

## Subsonic apps can't log in

- Check that `subsonic.enabled` is on: `http://<server-ip>:8080/rest/ping`
  should answer with a `<subsonic-response …>`. If it shows the web UI instead,
  the API is off.
- With logins on, the app needs your username and an **app password** from the
  Account page. The account password is refused on `/rest`.
- With logins off, the app uses `subsonic.username` and `subsonic.password` from
  the config.
- Use `http://`, not `https://`, unless Brassy is behind a reverse proxy with
  TLS. Some apps need "allow insecure connections" or similar switched on for
  plain HTTP.

## Spotify Soloist in the desktop app

- **The build has expired:** Soloist builds stop working 90 days after they are
  built, and the app then stops running it. Download a new build and save the
  app's Spotify settings again, which starts it.
- **Soloist isn't answering:** for a Soloist you run yourself, check that it was
  started with `--ws <address>:<port>`, that the app has the same address, and
  that a firewall lets the port through. A Soloist on another host has to listen
  on an address this Mac can reach, not `127.0.0.1`.
- **Not installed:** the binary path is empty, wrong or not executable. The app
  looks for it again every so often, so a binary installed later is found
  without other changes.
- **Not paired:** Soloist runs, but no Spotify account uses it yet. Pick it from
  the list of devices in the Spotify app.

## Logins

A lost admin password, a lost setup code and turning logins off again are
covered in [AUTH.md](AUTH.md#first-user-and-recovery).

## Reporting a problem

Open an issue with the Brassy version (`brassyd -version`), the OS, how you run
it (binary, container, service), the player model and firmware, and the relevant
part of a debug log. Replace IP addresses, MAC addresses, device IDs and names
in the log first.
