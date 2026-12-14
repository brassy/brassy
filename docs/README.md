# Docs

Each doc owns a topic and starts with a one-paragraph statement of its scope.
Which file owns which kind of fact is mapped in [AGENTS.md](../AGENTS.md).

## Writing

- Prose wraps at 80 columns; `make fmt` rewraps whole paragraphs with Prettier.
  Tables, headings, code blocks, frontmatter and long URLs are exempt.
- Relative Markdown links (`[text](path.md#anchor)`), so they work on GitHub and
  in any editor.
- Current state, not history: history is in git and CHANGELOG.md.
- Device behaviour not yet seen on real hardware is marked "to verify".

## Index

| Doc                                          | Covers                                                           |
| -------------------------------------------- | ---------------------------------------------------------------- |
| [USER_GUIDE.md](USER_GUIDE.md)               | Installing, music folders, playing on a WiiM, in a browser, apps |
| [TROUBLESHOOTING.md](TROUBLESHOOTING.md)     | Players not found or not playing, permissions, logins            |
| [ARCHITECTURE.md](ARCHITECTURE.md)           | Components, data flow, sequence diagrams, concurrency model      |
| [PROTOCOLS.md](PROTOCOLS.md)                 | Which protocols, why, and the implementation details             |
| [DATA_MODEL.md](DATA_MODEL.md)               | SQLite schema, scanner algorithm, album grouping rules           |
| [API.md](API.md)                             | REST and WebSocket API used by the web UI                        |
| [AUTH.md](AUTH.md)                           | User accounts and logins                                         |
| [WEB_UI.md](WEB_UI.md)                       | Frontend structure, views, UX                                    |
| [ROADMAP.md](ROADMAP.md)                     | Milestones M0–M8 with acceptance criteria                        |
| [DEVELOPMENT.md](DEVELOPMENT.md)             | Prerequisites, layout, make targets, testing                     |
| [RELEASING.md](RELEASING.md)                 | Release procedure and downstream steps                           |
| [LICENSING.md](LICENSING.md)                 | Clean-room policy, dependency licence allowlist                  |
| [FLAC_TIPS.md](FLAC_TIPS.md)                 | Inspecting and fixing FLAC tags with `metaflac`                  |
| [templates/handoff.md](templates/handoff.md) | Session handoff template                                         |
