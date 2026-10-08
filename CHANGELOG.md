# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/).
See [CONTRIBUTING.md](CONTRIBUTING.md) for how commit types map to the sections below.

## [Unreleased]

### Added

- Architecture and planning documentation: README, architecture, protocols, data model, API,
  web UI, roadmap, development, licensing and contributing guides.
- MIT license.
- `musicd` binary with configuration from defaults, `config.yaml`, `MUSICD_*` environment variables
  and flags, structured logging, `/healthz` and graceful shutdown.
- Web UI scaffold (Vue 3, Vite, Tailwind CSS v4) embedded in the binary, with a fallback to
  `index.html` for client-side routes.
- Makefile, CI (lint, tests, web build, license checks, commitlint, changelog guard), goreleaser
  configuration for Linux and macOS on amd64 and arm64, and a Docker image.

[Unreleased]: https://github.com/OWNER/music-server/commits/main
