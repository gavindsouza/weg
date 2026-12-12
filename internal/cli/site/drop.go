package site

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
)

// DropOptions holds what drop runs with.
type DropOptions struct {
	common
	Site     string
	Destroy  bool
	NoBackup bool
}

// NewCmdDrop returns the site drop command. runF replaces the run, for
// tests of the flags.
func NewCmdDrop(f *cmdutil.Factory, runF func(*DropOptions) error) *cobra.Command {
	opts := &DropOptions{common: newCommon(f)}
	cmd := &cobra.Command{
		Use:   "drop <site>",
		Short: "Drop a site",
		Long: `Drop a site: its database is deleted and its directory is archived by
Frappe. weg.toml loses the site and weg forgets it.

The site is backed up first, into .weg/backups/<site>/, unless --no-backup
says otherwise. On a terminal the command asks first; off a terminal it
exits 3 unless --destroy is given.

weg sync never drops a site; this is the one command that does.`,
		Args: cmdutil.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Site = args[0]
			if runF != nil {
				return runF(opts)
			}
			return opts.execute(cmd, false, opts.run)
		},
	}
	cmd.Flags().BoolVar(&opts.Destroy, "destroy", false, "Drop the site without asking")
	cmd.Flags().BoolVar(&opts.NoBackup, "no-backup", false, "Do not back the site up first")
	return cmd
}

func (o *DropOptions) run(ctx context.Context) error {
	b, err := env.Open(".")
	if err != nil {
		return err
	}
	if !o.Destroy {
		q := fmt.Sprintf("Drop %s? Its database is deleted and its directory archived.", o.Site)
		ok, cerr := o.IO.Confirm(q, false, "destroy")
		if cerr != nil {
			return cerr
		}
		if !ok {
			notef(o.progress(), "Nothing was dropped\n")
			return nil
		}
	}
	backup, err := env.DropSite(ctx, o.Runner, b, o.Site, o.NoBackup, o.applyOptions())
	if err != nil {
		return err
	}
	if backup.Dir != "" {
		notef(o.progress(), "Backup of %s is in %s\n", o.Site, backup.Dir)
	}
	notef(o.progress(), "Dropped %s\n", o.Site)
	return nil
}
