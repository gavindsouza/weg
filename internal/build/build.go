// Package build holds what the release build stamps into the binary, set
// with -ldflags -X on these variables, and falls back to Go's build info for
// a binary built with go install or go build. It imports only the standard
// library.
package build

import "runtime/debug"

// Version, Commit and Date describe the build. A build that does not stamp
// them reports a development version with no commit and no date.
var (
	Version = "dev"
	Commit  = ""
	Date    = ""
)

// Info is what Current reports. Release is true when the release build
// stamped the values.
type Info struct {
	Version string
	Commit  string
	Date    string
	Release bool
}

// readBuildInfo is replaced by tests.
var readBuildInfo = debug.ReadBuildInfo

// Current returns the stamped values when the release build set them and
// otherwise what Go recorded in the binary: the module version (a tag from
// go install, or the pseudo-version of a local build) and the vcs revision
// and time. Without either it reports "dev".
func Current() Info {
	if Version != "dev" {
		return Info{Version: Version, Commit: Commit, Date: Date, Release: true}
	}
	info := Info{Version: "dev", Commit: Commit, Date: Date}
	bi, ok := readBuildInfo()
	if !ok || bi == nil {
		return info
	}
	if v := bi.Main.Version; v != "" && v != "(devel)" {
		info.Version = v
	}
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			if info.Commit == "" {
				info.Commit = s.Value
			}
		case "vcs.time":
			if info.Date == "" {
				info.Date = s.Value
			}
		}
	}
	return info
}
