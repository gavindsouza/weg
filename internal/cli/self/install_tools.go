package self

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/toolchain"
)

// InstallToolsOptions holds what install-tools runs with.
type InstallToolsOptions struct {
	IO     *iostreams.IOStreams
	Runner run.Runner
	// Env is what the toolchain reads from the machine; tests replace it.
	Env toolchain.Env
}

const installToolsLong = `Install the pinned devbox and uv that are missing.

Each download is one pinned release archive, checked against its sha256
before anything is written. Tools already installed are skipped, so the
command is safe to run again. Nix is only checked: when it is missing,
weg prints the command that installs it and never runs it.

Every line goes to standard error; standard output stays empty. The exit
code is 0 unless an install fails.

Examples:
  weg self install-tools`

// NewCmdInstallTools returns the install-tools command. runF replaces the
// run, for tests of the flags; nil installs.
func NewCmdInstallTools(f *cmdutil.Factory, runF func(*InstallToolsOptions) error) *cobra.Command {
	env := toolchain.DefaultEnv()
	env.Getenv = f.Getenv
	opts := &InstallToolsOptions{IO: f.IOStreams, Runner: f.Runner, Env: env}
	return &cobra.Command{
		Use:   "install-tools",
		Short: "Install the pinned devbox and uv",
		Long:  installToolsLong,
		Args:  cmdutil.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if runF != nil {
				return runF(opts)
			}
			return installTools(cmd.Context(), opts)
		},
	}
}

// installTools installs the pinned devbox and uv that are missing. Nix is
// only reported, with the command that installs it.
func installTools(ctx context.Context, o *InstallToolsOptions) error {
	statuses, err := toolchain.Check(ctx, o.Runner, o.Env)
	if err != nil {
		return err
	}
	for _, st := range statuses {
		switch {
		case st.Found:
			_, _ = fmt.Fprintf(o.IO.ErrOut, "%s is installed: %s\n", st.Tool, st.Path)
		case st.Installable:
			if _, err := toolchain.Install(ctx, o.Env, st.Tool, o.IO.ErrOut); err != nil {
				return err
			}
		default:
			_, _ = fmt.Fprintf(o.IO.ErrOut, "%s is not installed.\n%s\n", st.Tool, st.Hint)
		}
	}
	return nil
}
