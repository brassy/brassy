# Brassy

A self-hosted music server (`brassyd`) with a Vue 3 + Tailwind web UI, serving a
local library to network players (WiiM first) over UPnP/DLNA, Slimproto and
OpenSubsonic.

This file is for any agent (or person) working in the tree; it is the one home
for how work is done here. README.md is the front door for users. This table is
the one map of where each kind of fact lives; everywhere else links to the home:

| Fact                                         | Home                                                          | Never                                 |
| -------------------------------------------- | ------------------------------------------------------------- | ------------------------------------- |
| What it is, quick start                      | [README.md](README.md)                                        |                                       |
| Install, configure, use                      | [docs/USER_GUIDE.md](docs/USER_GUIDE.md)                      |                                       |
| How work is done                             | AGENTS.md (this file)                                         | in CLAUDE.md or skills                |
| Commit format, types, scopes, branches, PRs  | [CONTRIBUTING.md](CONTRIBUTING.md)                            |                                       |
| Clean-room rules, dependency licences        | [docs/LICENSING.md](docs/LICENSING.md)                        |                                       |
| Security exposure, reporting a vulnerability | [SECURITY.md](SECURITY.md)                                    | in a public issue                     |
| What changed for users                       | [CHANGELOG.md](CHANGELOG.md)                                  | as a dump of the git log              |
| Milestones and their state                   | [docs/ROADMAP.md](docs/ROADMAP.md)                            |                                       |
| Unscheduled and rejected ideas               | [BACKLOG.md](BACKLOG.md), [backlogs/](backlogs/)              | in code comments                      |
| Why the code is shaped this way              | [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md), commit messages | beyond a one-line comment at the site |
| Protocols and device behaviour               | [docs/PROTOCOLS.md](docs/PROTOCOLS.md)                        |                                       |
| REST API, data model, logins, web UI         | [docs/README.md](docs/README.md#index)                        |                                       |
| Dev setup, make targets, testing             | [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md)                    |                                       |
| Release procedure                            | [docs/RELEASING.md](docs/RELEASING.md)                        |                                       |
| Failure modes and fixes                      | [docs/TROUBLESHOOTING.md](docs/TROUBLESHOOTING.md)            |                                       |
| How docs are written                         | [docs/README.md](docs/README.md#writing)                      |                                       |
| Template version and how it was rendered     | [.template.json](.template.json)                              | edited by hand                        |
| Current session state                        | `sessions/` (local only)                                      | committed                             |

## Status

Pre-1.0; the milestones and what has been verified on hardware are in
[docs/ROADMAP.md](docs/ROADMAP.md#status). Go, Node.js and pnpm versions are in
[docs/DEVELOPMENT.md](docs/DEVELOPMENT.md#prerequisites). The licence is
[MIT](LICENSE).

## Working on this

- **Committing is the maintainer's call.** Make the change, run the checks, say
  what happened and what couldn't be verified. A commit waits to be asked for.
  Pushing, merging, opening a PR and publishing anything each need their own
  explicit go-ahead; being asked once is not standing permission, and "commit"
  never implies "push".
- **Every commit is ready to publish.** Treat a commit as public the moment it
  is made: history is hard to rewrite and forks keep it. Nothing goes in that is
  a secret (API keys, tokens, passwords, `.env` files, WiiM or router
  credentials), personal data (email addresses, home paths, real LAN IPs, MACs,
  device serials or UUIDs, hostnames, Wi-Fi names), an unscrubbed log or capture
  from a real device, copyrighted media (real audio, album art, tag dumps of
  commercial releases), or a local artifact (binaries, `web/dist`,
  `node_modules`, the SQLite DB, the artwork cache). Use placeholders:
  `192.168.1.10`, `<wiim-ip>`, `/path/to/music`, `uuid:00000000-…`,
  `example.com`. Test media comes from `make fixtures`, never from a real
  library. The one exception is the album cover in
  `docs/images/desktop-spotify.webp`. When in doubt, leave it out and ask.
- **Clean-room only.** No code copied, ported or paraphrased from GPL or AGPL
  projects, which includes many music servers and players; follow
  [docs/LICENSING.md](docs/LICENSING.md).
- **Stage by path, never `git add -A` or `git add .`.** Stage in one command and
  commit only the index in the next (no `-a` or paths on `git commit`), so the
  staged diff is what gets reviewed.
- **`make check` and `make fmt-check` pass before every commit.** Local checks
  are the gate. After a push, one quick CI status check is fine; don't sit
  polling it.
- **CHANGELOG.md is part of the change, not a follow-up.** Anything a user would
  notice gets an entry in the same commit, placed and written as the
  CHANGELOG.md header describes.
- **One commit per logical change.** Never bundle unrelated fixes; split shared
  CHANGELOG and doc hunks between their commits too.
- **One home per fact.** Each fact has an owning doc (map above); everywhere
  else links to it. A fact in two places goes stale in one of them. Docs that a
  change makes wrong (behaviour, the API, protocols) are fixed in the same
  commit. When a section moves, fix the links into it.
- **Comments earn their line.** One line, unless it carries a constraint the
  code can't show (an external quirk, timing, a protocol rule). Around 12%
  comment lines reads right; more reads as bloat. Never narrate what the next
  line does.
- **Unverified claims say so.** Device capabilities (WiiM formats, gapless,
  Slimproto support) and other behaviour not yet confirmed on real hardware are
  marked "to verify" in docs until they are.
- **Licence headers are not touched.** Never remove or alter one; check LICENSE,
  THIRD_PARTY_NOTICES.md and docs/LICENSING.md and ask instead.
- **Settled decisions stay settled.** A rejected idea is recorded with its
  reason where the map above keeps ideas; don't pitch it again without new
  information.
- **A refusal is final.** If a guard, hook or permission prompt refuses a
  command, don't rephrase it, split it or route it through another tool. Stop
  and ask. A deny that asks for the same command to be re-run unchanged is a
  review, not a refusal: re-run it once every point it raises is settled.
- **Write for a stranger.** No first person, no "on my machine", no private
  context or half-finished TODOs in comments, docs or commit messages, and no
  profanity.

## Before committing

Every agent checks this by hand, whatever its tooling enforces:

1. `make check` and `make fmt-check` are green.
2. The staged diff (`git diff --cached`) has nothing from the publish-safety
   list above.
3. Docs are wrapped prose with relative links, and describe the current state
   rather than its history.
4. Re-read every comment the change adds; cut the ones that restate the code.
5. User-visible changes have their CHANGELOG line; docs the change made wrong
   are fixed; a backlog item it finishes is deleted.
6. Grep the change's key phrases across every touched file and the commit
   message: a rationale belongs in one place.

## Commits and branches

Message format, types, scopes, branch flow and pull requests are in
[CONTRIBUTING.md](CONTRIBUTING.md#commits).

- Only humans are credited in commit messages: no `Co-Authored-By` or other
  trailer naming an agent.
- A feature branch stays unmerged until the maintainer says to merge.
- Worktrees live next to the repo: `../brassy.<branch>`.
- Before reporting ahead/behind or unpushed counts, `git fetch -q` first: the
  maintainer pushes between sessions.

## Sessions and handoff

- End every piece of work with: the files changed and what each change does,
  anything not verified, and unpushed commits by short hash and subject.
- If work stops midway, say exactly what ran, what didn't, and what state things
  are left in.
- Session files go in `sessions/YYYY-MM-DD_NN_<kind>_<topic>.md` (local only,
  never committed), where `<kind>` is `handoff`, `plan`, `review` and so on.
  `NN` counts that day's files from `01`, whatever their kind, so the highest is
  the latest. Write a handoff for the next session as a new file each time; link
  earlier ones rather than repeating them.

Start a handoff from [docs/templates/handoff.md](docs/templates/handoff.md).

## Building and testing

```sh
make check      # the gate before every commit, with make fmt-check
make fmt        # fix what make fmt-check and the linters report
make test
make lint
```

Details live in [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md).

Releases follow [docs/RELEASING.md](docs/RELEASING.md).

## Go

- Standard library first; a new dependency needs a reason, a licence on the
  allowlist in [docs/LICENSING.md](docs/LICENSING.md) and a `make notices` run
  (`make desktop-notices` for `desktop/`) in the same commit.
- No CGO outside `desktop/`: release binaries are static and cross-compiled, so
  SQLite is `modernc.org/sqlite`.
- Logging is zerolog (`github.com/rs/zerolog`).
- `context.Context` is the first parameter of anything that does I/O or can
  block.
- `cmd/` only wires things together; logic lives in `internal/`. Protocol
  packages depend on the core, never the other way round.
- Packages are named for what they hold (`internal/logging`), with no `x`
  suffix; a library import that clashes gets an alias where it is imported.
- Golden files live in each package's `testdata/`; regenerate them with the
  test's `-update` flag, never by hand.
- Tests always run with the race detector (`make test-go`, and CI).

## Web UI

- `web/` is formatted and linted by vite-plus (`vp fmt`, `vp check`), not
  Prettier.
- `web/src/api/schema.d.ts` is generated from `api/openapi.yaml`: after editing
  the spec, run `pnpm -C web gen:api` and commit both; `make api-check` fails
  when they differ.
