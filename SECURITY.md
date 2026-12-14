# Security

<!-- prettier-ignore -->
> [!WARNING]
> **AI-assisted project**<br>
> This codebase was built with [Claude Code](https://claude.com/claude-code). It
> works for the author's specific setup but has not been independently audited.
> Review the code before running it in any security-sensitive or production
> environment.

Brassy reads the music folders it is given and writes only to its data directory
(the SQLite database, the artwork cache and its settings). It never changes
music files. It listens on the LAN: the HTTP port for the web UI, the API,
streams and OpenSubsonic, UPnP (SSDP and the MediaServer) and Slimproto; the
ports are listed in [docs/PROTOCOLS.md](docs/PROTOCOLS.md#ports-summary). It
holds a ListenBrainz token when scrobbling is set up and, with logins on,
password hashes and tokens; the desktop app holds the Spotify account it is
linked to. Logins are off by default: anyone on the network can then play,
browse and change settings. Turn them on ([docs/AUTH.md](docs/AUTH.md)) if the
network is shared, keep the HTTP port off the internet, and run it as an
unprivileged user, as the sample service files do.

## Reporting a vulnerability

Report it privately through
[GitHub's private vulnerability reporting](https://github.com/brassy/brassy/security/advisories/new),
not in a public issue. Include what you found, how to reproduce it, and the
version you ran. Expect an answer within a week; there is no bounty.

## Supported versions

Only the latest release gets fixes while the project is pre-1.0.
