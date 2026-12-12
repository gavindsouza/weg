package site

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/state"
)

// RestoreOptions holds what restore runs with.
type RestoreOptions struct {
	common
	Site      string
	From      string
	Overwrite bool
	// FromVersionChange restores the backup the recorded Frappe version
	// change took, for going back.
	FromVersionChange bool
}

// NewCmdRestore returns the site restore command. runF replaces the run,
// for tests of the flags.
func NewCmdRestore(f *cmdutil.Factory, runF func(*RestoreOptions) error) *cobra.Command {
	opts := &RestoreOptions{common: newCommon(f)}
	cmd := &cobra.Command{
		Use:   "restore <site>",
		Short: "Restore a site from a backup",
		Long: `Restore a site from a backup in .weg/backups/<site>/: the newest one, or the
directory --from names.

Restoring over a site that exists replaces its database and files. On a
terminal the command asks first; off a terminal it exits 3 unless
--overwrite is given. A site that was dropped needs no confirmation: its
site_config.json comes back from the backup.

--from-version-change restores the backup the last Frappe version change
took, with the site_config.json it saved, and takes the site off the
sites that going back left awaiting restore. See docs/version-change.md.`,
		Args: cmdutil.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Site = args[0]
			if runF != nil {
				return runF(opts)
			}
			return opts.execute(cmd, false, opts.run)
		},
	}
	cmd.Flags().StringVar(&opts.From, "from", "", "Backup directory to restore (default: the newest)")
	cmd.Flags().BoolVar(&opts.Overwrite, "overwrite", false, "Replace the site's data without asking")
	cmd.Flags().BoolVar(&opts.FromVersionChange, "from-version-change", false,
		"Restore the backup the last Frappe version change took")
	return cmd
}

func (o *RestoreOptions) run(ctx context.Context) error {
	b, err := env.Open(".")
	if err != nil {
		return err
	}
	if o.FromVersionChange {
		return o.fromVersionChange(ctx, b)
	}
	dir, err := o.backupDir(b)
	if err != nil {
		return err
	}
	rec, err := env.BackupAt(b, dir)
	if err != nil {
		return err
	}
	exists := siteExists(b, o.Site)
	if ok, cerr := o.confirm(exists, rec.Dir); cerr != nil || !ok {
		return cerr
	}
	if err = env.RestoreSite(ctx, o.Runner, b, o.Site, rec, !exists, o.applyOptions()); err != nil {
		return err
	}
	notef(o.progress(), "Restored %s from %s\n", o.Site, rec.Dir)
	return nil
}

// fromVersionChange restores the site from the backup the recorded
// version change took.
func (o *RestoreOptions) fromVersionChange(ctx context.Context, b env.Bench) error {
	if o.From != "" {
		return errs.Usage(errs.CodeUsage, "--from and --from-version-change name two backups; give one")
	}
	st, err := state.Load(b.Project.Root)
	if err != nil {
		return err
	}
	rec, err := env.VersionChangeBackup(st, o.Site)
	if err != nil {
		return err
	}
	if ok, cerr := o.confirm(siteExists(b, o.Site), rec.Dir); cerr != nil || !ok {
		return cerr
	}
	if err = env.RestoreFromVersionChange(ctx, o.Runner, b, o.Site, o.applyOptions()); err != nil {
		return err
	}
	notef(o.progress(), "Restored %s from %s, the backup the Frappe version change took\n", o.Site, rec.Dir)
	return nil
}

// siteExists reports whether site has a site_config.json in bench b.
func siteExists(b env.Bench, site string) bool {
	return slices.ContainsFunc(env.ListSites(b, &state.State{}), func(s env.SiteInfo) bool {
		return s.Name == site && s.Exists
	})
}

// confirm asks before restoring over a site that exists, unless
// --overwrite is given; off a terminal that is a refusal.
func (o *RestoreOptions) confirm(exists bool, dir string) (bool, error) {
	if !exists || o.Overwrite {
		return true, nil
	}
	q := fmt.Sprintf("Restore %s from %s? Its database and files are replaced.", o.Site, dir)
	ok, err := o.IO.Confirm(q, false, "overwrite")
	if err != nil {
		return false, err
	}
	if !ok {
		notef(o.progress(), "Nothing was restored\n")
	}
	return ok, nil
}

// backupDir returns the directory to restore: --from, else the newest of
// the site's backups, whose names sort by time.
func (o *RestoreOptions) backupDir(b env.Bench) (string, error) {
	if o.From != "" {
		abs, err := filepath.Abs(o.From)
		if err != nil {
			return "", errs.Failure(errs.CodeFailure, "resolve "+o.From, err)
		}
		return abs, nil
	}
	root := filepath.Join(b.Project.Root, env.BackupRoot, o.Site)
	entries, err := os.ReadDir(root)
	if err != nil && !os.IsNotExist(err) {
		return "", errs.Failure(errs.CodeFailure, "read "+root, err)
	}
	newest := ""
	for _, e := range entries {
		if e.IsDir() && e.Name() > newest {
			newest = e.Name()
		}
	}
	if newest == "" {
		return "", errs.Usage(errs.CodeNotFound, "no backup of "+o.Site+" under "+root+"; name one with --from")
	}
	return filepath.Join(root, newest), nil
}
