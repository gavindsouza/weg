// Package cli runs weg: it builds the root command on the real Factory,
// executes it and turns the outcome into the process exit status.
package cli

import (
	"os"
	"time"

	"github.com/gavindsouza/weg/internal/build"
	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

// NewFactory returns the Factory for a real process: the system streams,
// the exec Runner, the embedded compat table, the build's version, and the
// process environment and clock. Chatter allows everything until the root
// command replaces it with one that reads its own flags.
func NewFactory() *cmdutil.Factory {
	info := build.Current()
	return &cmdutil.Factory{
		IOStreams:    iostreams.System(),
		Runner:       run.Exec{},
		Profile:      compat.Lookup,
		Version:      info.Version,
		Commit:       info.Commit,
		BuildDate:    info.Date,
		ReleaseBuild: info.Release,
		Getenv:       os.Getenv,
		Now:          time.Now,
		Chatter:      func() cmdutil.Chatter { return cmdutil.Chatter{} },
	}
}
