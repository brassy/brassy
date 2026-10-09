// Package version holds build information injected with -ldflags.
package version

// These are set at build time with -ldflags "-X github.com/tallica/music-server/internal/version.Version=...".
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)
