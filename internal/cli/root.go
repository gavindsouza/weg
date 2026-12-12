// Package cli builds the weg command tree and runs it.
package cli

import (
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/cmd"
	"github.com/gavindsouza/weg/internal/build"
	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/output"
	"github.com/gavindsouza/weg/internal/run"
)

// NewFactory returns the Factory for a real process: the system streams,
// the exec Runner, the embedded compat table, the build's version, the
// process environment and clock, and the chatter the legacy output flags
// set.
func NewFactory() *cmdutil.Factory {
	return &cmdutil.Factory{
		IOStreams: iostreams.System(),
		Runner:    run.Exec{},
		Profile:   compat.Lookup,
		Version:   build.Version,
		Commit:    build.Commit,
		BuildDate: build.Date,
		Getenv:    os.Getenv,
		Now:       time.Now,
		Chatter:   legacyChatter,
	}
}

// legacyChatter reads the verbosity and format the legacy root's -q,
// --log-level and -o flags set in its PersistentPreRunE.
func legacyChatter() cmdutil.Chatter {
	return cmdutil.Chatter{
		Quiet: output.Level < output.VerbosityNormal,
		JSON:  output.EffectiveFormat() == output.FormatJSON,
	}
}

// NewCmdRoot returns the root command, with the commands built from f
// attached. The legacy root mounts them (see cmd.Root) until the legacy
// tree is drained and a fresh root replaces it.
//
// The legacy root object stays the root, rather than sitting under a new
// one. A separate cobra root above it would change the help output, and
// cobra runs only the nearest PersistentPreRunE (EnableTraverseRunHooks is
// a process-wide switch), so the legacy -C handling and output setup would
// stop running.
func NewCmdRoot(f *cmdutil.Factory) *cobra.Command {
	return cmd.Root(f)
}
