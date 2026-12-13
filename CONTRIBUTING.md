# Contributing

## Ground rules

1. **Clean-room.** Don't copy, translate or paraphrase code from GPL/AGPL projects, which includes
   many existing music servers and players. Implement protocols from public specifications and
   documentation, never by porting another implementation. See
   [docs/LICENSING.md](docs/LICENSING.md).
2. **Dependencies** must be on the license allowlist in [docs/LICENSING.md](docs/LICENSING.md).
   `make licenses` checks this.
3. All code is contributed under the project's [MIT license](LICENSE).

## Commit messages: Conventional Commits 1.0.0

We follow [Conventional Commits 1.0.0](https://www.conventionalcommits.org/en/v1.0.0/).

```
<type>(<scope>)!: <description>

[optional body]

[optional footer(s)]
```

### Types

| Type | Use for | SemVer | Changelog section |
|---|---|---|---|
| `feat` | New user-facing functionality | minor | Added |
| `fix` | Bug fix | patch | Fixed |
| `perf` | Performance improvement | patch | Changed |
| `refactor` | Code change without behaviour change | none | (omitted) |
| `docs` | Documentation only | none | (omitted, or Changed for user docs) |
| `test` | Tests only | none | (omitted) |
| `build` | Build system, dependencies, goreleaser | none | (omitted, or Security for dependency CVE bumps) |
| `ci` | CI configuration | none | (omitted) |
| `chore` | Anything else (tooling, housekeeping) | none | (omitted) |
| `revert` | Reverts a previous commit | depends | Removed / Fixed |

Deprecations and removals use `feat` or `fix` with a body that explains them. They go under
**Deprecated** and **Removed**. Security fixes go under **Security**.

### Breaking changes

You can mark a breaking change with `!` after the type or scope (`feat(api)!: …`), or with a footer:

```
BREAKING CHANGE: /api/v1/queue now returns items wrapped in {"items": [...]}
```

A breaking change triggers a **major** bump. While the version is `0.x`, it bumps the minor version instead.

### Scopes

Scopes follow the package layout (see [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md)):

`config`, `scanner`, `library`, `store`, `stream`, `transcode` (planned), `artwork`, `playback`,
`devices` (the device registry), `server` (HTTP server and shutdown), `upnp` (control point and
MediaServer), `slimproto`, `linkplay`, `subsonic`, `api`, `events`, `web`, `deps`, `release`,
`docs`, `protocols`, `ci`, `auth` (accounts and logins), `listenbrainz` (scrobbling),
`desktop` (the macOS desktop app).

### Examples

```
feat(scanner): read ReplayGain tags from Vorbis comments and ID3v2
fix(upnp): escape ampersands in DIDL-Lite titles
perf(store): add covering index for album listing by added_at
feat(api)!: paginate /api/v1/albums with cursor instead of offset
docs(protocols): document WiiM Pro sample-rate matrix
build(deps): bump modernc.org/sqlite to v1.x
```

## Changelog: Keep a Changelog 1.1.0

[CHANGELOG.md](CHANGELOG.md) follows [Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/).

- Every user-visible change adds a line under `## [Unreleased]`, in the right category: **Added**,
  **Changed**, **Deprecated**, **Removed**, **Fixed** or **Security**.
- Write entries for humans. Describe the effect, not the commit message. Link the issue or PR when there is one.
- At release time, `[Unreleased]` is renamed to `[x.y.z] - YYYY-MM-DD`, a new empty
  `[Unreleased]` is added, and the compare links at the bottom are updated.
- [git-cliff](https://git-cliff.org) (MIT/Apache-2.0) can *draft* entries from Conventional Commits
  (`git cliff --unreleased`). A human still edits the result. The changelog is curated, not a dump of the git log.

## Branches and pull requests

- `master` is always releasable. Work happens on short-lived branches such as `feat/upnp-gapless` or
  `fix/didl-escaping`.
- PR titles follow Conventional Commits too, because squash-merge uses the PR title as the commit message.
- Every PR must:
  - pass `make check` (lint, tests, license check) and the commitlint check in CI
  - update `CHANGELOG.md` if the change is user-visible
  - update the relevant `docs/*.md` if behaviour, API or protocols change

## Releases

1. Make sure `CHANGELOG.md` `[Unreleased]` is complete.
2. Decide the version from the commits since the last tag (see the SemVer column above).
3. Move the entries to `## [x.y.z] - YYYY-MM-DD` and update the compare links.
4. Commit `chore(release): vX.Y.Z`, tag it `vX.Y.Z`, and push. CI runs goreleaser, which builds the
   binaries, the Docker image and the checksums.

## Tooling enforced in CI (set up in milestone M0)

- `commitlint` with `@commitlint/config-conventional` checks the PR title and the commits.
- A changelog guard fails a PR labelled `user-facing` that doesn't touch `CHANGELOG.md`.
- `go-licenses check ./...` and the web license check reject any dependency that isn't on the allowlist.
- The checks in `make check`: `go vet`, golangci-lint, `go test -race`, and the web lint, typecheck and tests.
- `web/src/api/schema.d.ts` must match `api/openapi.yaml` (regenerate with `pnpm -C web gen:api`).
