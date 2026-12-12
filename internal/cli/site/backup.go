package site

import (
	"context"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/result"
)

// BackupOptions holds what backup runs with.
type BackupOptions struct {
	common
	Site   string
	Output result.Options
}

// NewCmdBackup returns the site backup command. runF replaces the run,
// for tests of the flags.
func NewCmdBackup(f *cmdutil.Factory, runF func(*BackupOptions) error) *cobra.Command {
	opts := &BackupOptions{common: newCommon(f)}
	cmd := &cobra.Command{
		Use:   "backup [<site>]",
		Short: "Back a site up",
		Long: `Back a site up, files included, into .weg/backups/<site>/<time>/ with a copy
of its site_config.json. weg never removes a backup.

Without a site it takes the default one. stdout is the backup directory;
--json prints the record of the backup instead, with paths relative to the
bench.`,
		Args: cmdutil.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				opts.Site = args[0]
			}
			if runF != nil {
				return runF(opts)
			}
			return opts.execute(cmd, opts.Output.JSON, opts.run)
		},
	}
	cmd.Flags().BoolVar(&opts.Output.JSON, "json", false, "Print the backup's record as JSON")
	return cmd
}

func (o *BackupOptions) run(ctx context.Context) error {
	b, err := env.Open(".")
	if err != nil {
		return err
	}
	site, err := frappe.ResolveSite(b.Project, b.Frappe, o.Site, o.Getenv)
	if err != nil {
		return err
	}
	rec, err := env.BackupSite(ctx, o.Runner, b, site, o.applyOptions())
	if err != nil {
		return err
	}
	if o.Output.JSON {
		return result.Write(o.IO, rec, o.Output)
	}
	return writeLine(o.IO.Out, filepath.Join(b.Dir, rec.Dir))
}
