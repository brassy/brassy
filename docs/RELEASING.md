# Releasing

How a version of Brassy is cut. CHANGELOG.md is the source of truth: the release
notes are its section for the tag, and `make release-notes` refuses a tag
without one, so a release never goes out with empty notes.

## When

Suggest a release once `## [Unreleased]` has built up enough to be worth a
version, not after every fix. Each milestone in [ROADMAP.md](ROADMAP.md) ends in
one.

## Version

[SemVer](https://semver.org/). Choose the bump from `[Unreleased]`:

- **major**: a breaking change, a new required setting, a removed flag or API
  (pre-1.0, this is a minor bump instead).
- **minor**: new features, flags or settings.
- **patch**: fixes only.

## Steps

1. `git fetch -q` and confirm `master` is clean and up to date with its remote.
2. `make check` passes.
3. In CHANGELOG.md, rename `## [Unreleased]` to `## [X.Y.Z] - YYYY-MM-DD`, add a
   fresh empty `## [Unreleased]` above it, and tidy the entries (merge
   duplicates, rewrite lines a later change superseded).
4. Update the links at the bottom:
   ```
   [Unreleased]: https://github.com/brassy/brassy/compare/vX.Y.Z...master
   [X.Y.Z]: https://github.com/brassy/brassy/compare/vPREV...vX.Y.Z
   ```
5. Check the notes: `make release-notes TAG=vX.Y.Z`.
6. Commit only CHANGELOG.md: `chore(release): vX.Y.Z`.
7. Tag: `git tag -a vX.Y.Z -m "vX.Y.Z"`.
8. **Stop and ask** before pushing: `git push && git push origin vX.Y.Z`.

Pushing the tag publishes the release: CI runs the checks on the tagged commit
and, only if they all pass, GoReleaser builds the archives and the
`ghcr.io/brassy/brassyd` image and creates a draft GitHub release with these
notes. A macOS job then builds Brassy.app and adds it to the draft. Review the
draft, check that `brassy_X.Y.Z_macos_arm64.zip` and its `.sha256` file are
there, then publish it.

If the macOS job fails, for want of a runner say, re-run it alone with
`gh run rerun <run-id> --failed`. Or, on a Mac, at the tagged commit, run
`make desktop-zip` and
`gh release upload vX.Y.Z bin/brassy_X.Y.Z_macos_arm64.zip{,.sha256}`.

`make release-snapshot` runs GoReleaser locally into `dist/` without publishing;
`make release-check` validates `.goreleaser.yaml`.

## File names

Files attached to a release are named `<name>_<version>_<os>_<arch>.<ext>`:
lowercase, joined by underscores, without the tag's leading `v`. A macOS app
uses `macos` as its OS; command-line binaries keep Go's `darwin`. Only a
universal binary leaves out the arch.

## Downstream

- Homebrew: once the release is out, update both files in the
  [homebrew-tap](https://github.com/tallica/homebrew-tap) repo; until then
  `brew upgrade` stays on the version before.
  - `Formula/brassyd.rb`: the version in each `url`, and each `sha256` from the
    release's `checksums.txt`.
  - `Casks/brassy.rb`: `version`, and `sha256` from the app zip's `.sha256`
    file. Its `url` must match the zip's name, which changes after v0.17.1.
