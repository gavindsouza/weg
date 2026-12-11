// Package self holds the self command group: managing weg itself and the
// tools it needs.
package self

import (
	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
)

const selfLong = `Manage the weg CLI tool and its system-level dependencies.

update replaces a release build of weg with the latest release, after
checking the download against the release checksums and, when gh is
installed, its build provenance.

install-tools installs the pinned devbox and uv into weg's own prefix. Nix
is only checked: weg prints the command that installs it and never runs it.

Examples:
  weg self update --check
  weg self install-tools`

// NewCmdSelf returns the self group.
func NewCmdSelf(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "self",
		Short: "Manage weg itself and its dependencies",
		Long:  selfLong,
		Args:  cmdutil.NoArgs,
	}
	cmd.AddCommand(NewCmdInstallTools(f, nil), NewCmdUpdate(f, nil))
	return cmd
}
