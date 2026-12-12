package cmd

import (
	"fmt"

	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/toolchain"
	"github.com/spf13/cobra"
)

var selfCmd = &cobra.Command{
	Use:   "self",
	Short: "Manage weg itself and its dependencies",
	Long: `Manage the weg CLI tool and its system-level dependencies.

Examples:
  weg self install-tools   # Install devbox, direnv, etc`,
}

var installCmd = &cobra.Command{
	Use:   "install-tools",
	Short: "Install required tools (devbox, direnv, etc)",
	Long: `Install system tools required by weg.

Installs devbox, direnv, and other dependencies needed to manage
Frappe environments. Safe to run multiple times — already-installed
tools are skipped.

Examples:
  weg self install-tools`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return installTools(cmd, iostreams.System())
	},
}

// installTools installs the pinned devbox and uv that are missing. Nix is
// only reported, with the command that installs it.
func installTools(cmd *cobra.Command, io *iostreams.IOStreams) error {
	env := toolchain.DefaultEnv()
	statuses, err := toolchain.Check(cmd.Context(), run.Exec{}, env)
	if err != nil {
		return err
	}
	for _, st := range statuses {
		switch {
		case st.Found:
			_, _ = fmt.Fprintf(io.ErrOut, "%s is installed: %s\n", st.Tool, st.Path)
		case st.Installable:
			if _, err := toolchain.Install(cmd.Context(), env, st.Tool, io.ErrOut); err != nil {
				return err
			}
		default:
			_, _ = fmt.Fprintf(io.ErrOut, "%s is not installed.\n%s\n", st.Tool, st.Hint)
		}
	}
	return nil
}

func init() {
	selfCmd.AddCommand(installCmd)
	rootCmd.AddCommand(selfCmd)
}
