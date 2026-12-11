// Package remote builds the remote command group: the commands that clone
// a Frappe site's customizations into a git export, keep the two in step
// and keep the site's credentials.
package remote

import (
	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
)

// NewCmdRemote returns the remote command group with its subcommands. No
// command here sets a PersistentPreRunE: cobra runs only the nearest one,
// and the root's sets up -C and the output flags.
func NewCmdRemote(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "remote",
		Short: "Work with remote Frappe sites",
		Long: `Work with remote Frappe sites without direct bench access.

An export is a git repository that mirrors a site's customizations: its
DocTypes, custom fields, scripts, reports, print formats and the other
types weg exports, one file per document. Clone creates the export and
records the site's history as commits on the site branch weg/site/<name>.
Pull brings the site's later changes onto that branch and merges them into
the branch you work on. You edit the files and commit them with git, and
push sends your commits to the site; sync is a pull followed by a push.

Credentials come from --api-key and --api-secret, from WEG_API_KEY and
WEG_API_SECRET, or from the ones login saved for the site.

Example workflow:
  weg remote login https://mysite.frappe.cloud
  weg remote clone https://mysite.frappe.cloud mysite
  cd mysite
  # Edit files and commit them...
  weg remote pull
  weg remote sync

See docs/remote.md for the full behaviour.`,
	}
	cmd.AddCommand(
		NewCmdClone(f, nil),
		NewCmdPull(f, nil),
		NewCmdPush(f, nil),
		NewCmdSync(f, nil),
		NewCmdStatus(f, nil),
		NewCmdLogin(f, nil),
		NewCmdLogout(f, nil),
	)
	return cmd
}
