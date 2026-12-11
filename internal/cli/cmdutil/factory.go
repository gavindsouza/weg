// Package cmdutil holds what commands share.
package cmdutil

import (
	"time"

	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

// Factory carries the dependencies of every command. In the GitHub CLI
// style, each command constructor takes a Factory and reads what it needs
// from it, so tests build their own Factory with fake streams and a fake
// Runner instead of reaching for process globals.
type Factory struct {
	IOStreams *iostreams.IOStreams
	Runner    run.Runner
	Profile   func(major int) (compat.Profile, error)
	Version   string
	// Commit and BuildDate are stamped by the release build or read from
	// Go's build info; empty when unknown.
	Commit    string
	BuildDate string
	// ReleaseBuild is true when the binary came from a weg release build,
	// so self update may replace it.
	ReleaseBuild bool
	// Getenv reads the environment, so a test can hand a command its own.
	Getenv func(string) string
	// Now is the clock.
	Now func() time.Time
	// Chatter reports how much progress a command may print. It is read
	// when the command runs, after the root has parsed its output flags.
	Chatter func() Chatter
}

// Chatter is what the output flags allow beyond a command's data and its
// failures.
type Chatter struct {
	// Quiet drops progress, notes and warnings; failures still print.
	Quiet bool
}
