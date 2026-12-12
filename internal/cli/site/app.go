package site

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
)

// InstallAppOptions holds what install-app runs with.
type InstallAppOptions struct {
	common
	Site string
	Apps []string
}

// NewCmdInstallApp returns the site install-app command. runF replaces
// the run, for tests of the arguments.
func NewCmdInstallApp(f *cmdutil.Factory, runF func(*InstallAppOptions) error) *cobra.Command {
	opts := &InstallAppOptions{common: newCommon(f)}
	return &cobra.Command{
		Use:   "install-app <site> <app>...",
		Short: "Install apps on a site",
		Long: `Install apps of the bench on a site and list them for the site in weg.toml.
The apps must be fetched already; weg sync fetches them.`,
		Args: cmdutil.MinimumArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Site, opts.Apps = args[0], args[1:]
			if runF != nil {
				return runF(opts)
			}
			return opts.execute(cmd, false, opts.run)
		},
	}
}

func (o *InstallAppOptions) run(ctx context.Context) error {
	b, err := env.Open(".")
	if err != nil {
		return err
	}
	for _, app := range o.Apps {
		if err = env.InstallApp(ctx, o.Runner, b, o.Site, app, o.applyOptions()); err != nil {
			return err
		}
		notef(o.progress(), "Installed %s on %s\n", app, o.Site)
	}
	return nil
}

// UninstallAppOptions holds what uninstall-app runs with.
type UninstallAppOptions struct {
	common
	Site     string
	App      string
	Destroy  bool
	NoBackup bool
}

// NewCmdUninstallApp returns the site uninstall-app command. runF
// replaces the run, for tests of the flags.
func NewCmdUninstallApp(f *cmdutil.Factory, runF func(*UninstallAppOptions) error) *cobra.Command {
	opts := &UninstallAppOptions{common: newCommon(f)}
	cmd := &cobra.Command{
		Use:   "uninstall-app <site> <app>",
		Short: "Remove an app from a site",
		Long: `Remove an app from a site: its tables and data on that site are deleted.

The site is backed up first, into .weg/backups/<site>/, unless --no-backup
says otherwise. On a terminal the command asks first; off a terminal it
exits 3 unless --destroy is given.`,
		Args: cmdutil.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Site, opts.App = args[0], args[1]
			if runF != nil {
				return runF(opts)
			}
			return opts.execute(cmd, false, opts.run)
		},
	}
	cmd.Flags().BoolVar(&opts.Destroy, "destroy", false, "Delete the app's data without asking")
	cmd.Flags().BoolVar(&opts.NoBackup, "no-backup", false, "Do not back the site up first")
	return cmd
}

func (o *UninstallAppOptions) run(ctx context.Context) error {
	b, err := env.Open(".")
	if err != nil {
		return err
	}
	if !o.Destroy {
		q := fmt.Sprintf("Remove %s from %s? Its data on the site is deleted.", o.App, o.Site)
		ok, cerr := o.IO.Confirm(q, false, "destroy")
		if cerr != nil {
			return cerr
		}
		if !ok {
			notef(o.progress(), "Nothing was removed\n")
			return nil
		}
	}
	backup, err := env.UninstallApp(ctx, o.Runner, b, o.Site, o.App, o.NoBackup, o.applyOptions())
	if err != nil {
		return err
	}
	if backup.Dir != "" {
		notef(o.progress(), "Backup of %s is in %s\n", o.Site, backup.Dir)
	}
	notef(o.progress(), "Removed %s from %s\n", o.App, o.Site)
	return nil
}
