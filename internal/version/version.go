package version

import "fmt"

// These variables are populated at build time via -ldflags.
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

func Summary() string {
	if Commit != "" && Commit != "none" && len(Commit) > 7 {
		return fmt.Sprintf("%s (%s)", Version, Commit[:7])
	}
	if Commit != "" && Commit != "none" {
		return fmt.Sprintf("%s (%s)", Version, Commit)
	}
	return Version
}
