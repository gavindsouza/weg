// Package db holds the db command group: SQL and a database shell on a
// local bench.
package db

import (
	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
)

const dbLong = `Run SQL on the site's database or open its database shell.

Both commands are local only: a remote site has no SQL access, so --url is
refused with exit code 2. Migrations are Frappe's own command:
weg bench migrate.

Examples:
  weg db query 'SELECT name FROM tabUser LIMIT 5'
  weg db query --write "UPDATE tabToDo SET status = 'Closed'"
  weg db console`

// NewCmdDB returns the db group. It has no PersistentPreRunE: cobra runs
// only the nearest one, and the root's handles -C and the output setup.
func NewCmdDB(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "db <command>",
		Short: "Run SQL and open the database shell",
		Long:  dbLong,
		Args:  cmdutil.NoArgs,
	}
	cmd.AddCommand(NewCmdQuery(f, nil), NewCmdConsole(f, nil))
	return cmd
}

// refuseURL is the usage error for --url, which local-only commands
// accept only to refuse. It runs before any project lookup.
func refuseURL(cmd, url string) error {
	if url == "" {
		return nil
	}
	return errs.Usage(errs.CodeUsage, cmd+" is local only; --url targets a remote site, which has no SQL access")
}
