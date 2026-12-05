// Package cli builds the weg command tree and runs it.
package cli

import (
	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/cmd"
	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

// NewFactory returns the Factory for a real process: the system streams,
// the exec Runner, the embedded compat table and the build's version.
func NewFactory() *cmdutil.Factory {
	return &cmdutil.Factory{
		IOStreams: iostreams.System(),
		Runner:    run.Exec{},
		Profile:   compat.Lookup,
		Version:   cmd.Version,
	}
}

// NewCmdRoot returns the root command. New commands attach here as
// NewCmdX(f, nil) until the legacy tree is drained and a fresh root
// replaces it.
//
// The legacy root object stays the root, rather than sitting under a new
// one. A separate cobra root above it would change the help output, and
// cobra runs only the nearest PersistentPreRunE (EnableTraverseRunHooks is
// a process-wide switch), so the legacy -C handling and output setup would
// stop running.
func NewCmdRoot(_ *cmdutil.Factory) *cobra.Command {
	return cmd.Root()
}
