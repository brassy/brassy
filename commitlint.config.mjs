// Conventional Commits; types and scopes are documented in CONTRIBUTING.md.
export default {
  extends: ["@commitlint/config-conventional"],
  // Dependabot writes "build(deps): Bump ..." with a capital B, which
  // subject-case refuses; its commits and PR titles are not ours to fix.
  ignores: [(message) => /^build\(deps(-dev)?\): Bump /.test(message)],
  rules: {
    "body-max-line-length": [0],
    "scope-enum": [
      2,
      "always",
      [
        "config",
        "scanner",
        "library",
        "store",
        "stream",
        "transcode",
        "artwork",
        "playback",
        "devices",
        "server",
        "upnp",
        "slimproto",
        "linkplay",
        "subsonic",
        "api",
        "events",
        "auth",
        "listenbrainz",
        "spotify",
        "web",
        "desktop",
        "deps",
        "release",
        "docs",
        "protocols",
        "ci",
      ],
    ],
  },
};
