// Package version holds build-time identity for TermClash.
package version

// Values are overridden by -ldflags "-X github.com/termclash/termclash/internal/version.Version=...".
var (
	Version   = "0.1.0-dev"
	Commit    = "unknown"
	BuildDate = "unknown"
)

const UserAgent = "TermClash"
