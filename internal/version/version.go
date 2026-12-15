// Package version holds build metadata stamped in by the Makefile and
// GoReleaser via -ldflags.
package version

import "fmt"

var (
	Version = "dev"
	Commit  = ""
	Date    = ""
)

// ShortCommit is Commit cut to seven characters, as shown to users.
func ShortCommit() string {
	if len(Commit) > 7 {
		return Commit[:7]
	}
	return Commit
}

func String() string {
	if Commit == "" {
		return Version
	}
	return fmt.Sprintf("%s (%s, %s)", Version, ShortCommit(), Date)
}
