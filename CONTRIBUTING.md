# Contributing

How changes get into Brassy. The working rules for agents and people alike are
in [AGENTS.md](AGENTS.md); this file owns the commit, branch and PR formats.

## Ground rules

1. **Clean-room.** Don't copy, translate or paraphrase code from GPL/AGPL
   projects, which includes many existing music servers and players. Implement
   protocols from public specifications and documentation, never by porting
   another implementation. See [docs/LICENSING.md](docs/LICENSING.md).
2. **Dependencies** must be on the licence allowlist in
   [docs/LICENSING.md](docs/LICENSING.md). `make check` checks this.
3. All code is contributed under the project's [MIT license](LICENSE).

## Checks

`make check` and `make fmt-check` are the gate before every commit
([make targets](docs/DEVELOPMENT.md#make-targets)). The full pre-commit list is
in [AGENTS.md](AGENTS.md#before-committing).

## Commits

[Conventional Commits 1.0.0](https://www.conventionalcommits.org/), checked by
commitlint ([commitlint.config.mjs](commitlint.config.mjs)).

```
<type>(<scope>): <lowercase imperative subject>

Why the change was needed and what it affects, in one or two short
paragraphs.
```

- Subject: lowercase, imperative, plain English, no trailing period:
  `fix(upnp): escape ampersands in DIDL-Lite titles`.
- Body: why and what it affects, not how it works. Omit it for trivial commits.

| Type       | Use for                    | SemVer  | CHANGELOG section                       |
| ---------- | -------------------------- | ------- | --------------------------------------- |
| `feat`     | New user-visible behaviour | minor   | Added                                   |
| `fix`      | A bug fix                  | patch   | Fixed                                   |
| `perf`     | Faster, same behaviour     | patch   | Changed                                 |
| `refactor` | Internal restructuring     | none    | none                                    |
| `docs`     | Documentation only         | none    | none, or Changed for user docs          |
| `test`     | Tests only                 | none    | none                                    |
| `build`    | Build system, dependencies | none    | none, or Security for a CVE bump        |
| `ci`       | CI configuration           | none    | none                                    |
| `chore`    | Anything else              | none    | none                                    |
| `revert`   | Reverting a commit         | depends | as the reverted change, Removed / Fixed |

A breaking change adds `!` after the type or scope (`feat(api)!: …`) and a
`BREAKING CHANGE:` footer; its CHANGELOG line is marked **Breaking**. It bumps
the major version, or the minor one while the version is `0.x`. Deprecations and
removals use `feat` or `fix` with a body that explains them, and go under
Deprecated and Removed; security fixes go under Security.

Scopes follow the package layout ([docs/DEVELOPMENT.md](docs/DEVELOPMENT.md))
and are enforced by commitlint; change
[commitlint.config.mjs](commitlint.config.mjs) and this table together:

| Scope          | Area                                    |
| -------------- | --------------------------------------- |
| `config`       | Configuration loading                   |
| `scanner`      | Library scanning and tag parsing        |
| `library`      | Read-side library queries               |
| `store`        | SQLite, migrations, queries             |
| `stream`       | The stream handler                      |
| `transcode`    | Transcoding (planned)                   |
| `artwork`      | Cover art                               |
| `playback`     | Sessions, queue, the `Player` interface |
| `devices`      | The device registry                     |
| `server`       | The HTTP server and shutdown            |
| `upnp`         | UPnP control point and MediaServer      |
| `slimproto`    | The Slimproto driver                    |
| `linkplay`     | The WiiM HTTP API                       |
| `subsonic`     | OpenSubsonic                            |
| `api`          | The REST API and `api/openapi.yaml`     |
| `events`       | The event bus                           |
| `auth`         | Accounts and logins                     |
| `listenbrainz` | Scrobbling                              |
| `spotify`      | The Spotify integration                 |
| `web`          | The web UI                              |
| `desktop`      | The macOS desktop app                   |
| `deps`         | Dependency bumps                        |
| `release`      | Release commits                         |
| `docs`         | Docs across topics                      |
| `protocols`    | [docs/PROTOCOLS.md](docs/PROTOCOLS.md)  |
| `ci`           | CI workflows                            |

Examples:

```
feat(scanner): read ReplayGain tags from Vorbis comments and ID3v2
fix(upnp): escape ampersands in DIDL-Lite titles
perf(store): add covering index for album listing by added_at
feat(api)!: paginate /api/v1/albums with cursor instead of offset
build(deps): bump modernc.org/sqlite to v1.x
```

## Branches

- `master` is the default branch and always works.
- Small fixes are committed on `master` directly.
- Multi-step work goes on `feat/<topic>` (or `fix/<topic>`) and is merged with a
  merge commit, not squashed, so the history of each step survives.

## Pull requests

- Title: in commit format (`feat(api): …`); CI lints it with the commits.
- Body follows [the PR template](.github/pull_request_template.md): what changed
  for users, how it works, and a test plan whose unchecked boxes say plainly
  what wasn't verified.
- A PR with a user-facing change carries the `user-facing` label and a CHANGELOG
  entry; once labelled, CI fails it without the entry.
- A PR that changes behaviour, the API or protocols updates the `docs/*.md` it
  made wrong.
