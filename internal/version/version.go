package version

import "fmt"

var (
	Version = "dev"
	Commit  = "unknown"
	Date    = "unknown"
)

func String() string {
	return fmt.Sprintf("JLUDrip %s (commit=%s date=%s)", Version, Commit, Date)
}
