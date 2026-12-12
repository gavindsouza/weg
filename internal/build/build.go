// Package build holds what the release build stamps into the binary, set
// with -ldflags -X on these variables. It imports nothing.
package build

// Version, Commit and Date describe the build. A build that does not stamp
// them reports a development version with no commit and no date.
var (
	Version = "dev"
	Commit  = ""
	Date    = ""
)
