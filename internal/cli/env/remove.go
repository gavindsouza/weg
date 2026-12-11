package env

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

// RemoveOptions holds what remove runs with.
type RemoveOptions struct {
	IO      *iostreams.IOStreams
	Runner  run.Runner
	Chatter func() cmdutil.Chatter
	Getenv  func(string) string

	App string
	Yes bool
}

const removeLong = `Remove an app from the bench.

remove uninstalls the app's Python package, deletes its table from
weg.toml and its line from sites/apps.txt, deletes the checkout in
apps/<app> and makes weg forget it. An app that links to a directory (path
in weg.toml) loses only the link.

It refuses, with exit 3, an app a site still has and prints the weg site
uninstall-app command for each such site, and a checkout with uncommitted
changes. frappe cannot be removed.

On a terminal remove asks first. Off one it exits 3 unless --yes is given:
what is deleted is a clean checkout that can be fetched again.

Examples:
  weg remove hrms
  weg remove hrms --yes`

// NewCmdRemove returns the remove command. runF replaces the run, for
// tests of the flags.
func NewCmdRemove(f *cmdutil.Factory, runF func(*RemoveOptions) error) *cobra.Command {
	opts := &RemoveOptions{IO: f.IOStreams, Runner: f.Runner, Chatter: f.Chatter, Getenv: f.Getenv}
	cmd := &cobra.Command{
		Use:   "remove <app>",
		Short: "Remove an app from the bench",
		Long:  removeLong,
		Args:  cmdutil.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.App = args[0]
			if runF != nil {
				return runF(opts)
			}
			ctx, stop := cmdutil.InterruptContext(cmd.Context())
			defer stop()
			return cmdutil.Interrupted(ctx, runRemove(ctx, opts))
		},
	}
	cmd.Flags().BoolVarP(&opts.Yes, "yes", "y", false, "Remove without asking")
	return cmd
}

func runRemove(ctx context.Context, o *RemoveOptions) error {
	b, err := env.Open(".")
	if err != nil {
		return err
	}
	if !o.Yes {
		q := fmt.Sprintf("Remove %s? Its checkout in apps/%s is deleted.", o.App, o.App)
		ok, cerr := o.IO.Confirm(q, false, "yes")
		if cerr != nil {
			return cerr
		}
		if !ok {
			notef(progress(o.IO, o.Chatter), "Nothing was removed\n")
			return nil
		}
	}
	w := progress(o.IO, o.Chatter)
	if err = env.RemoveApp(ctx, o.Runner, b, o.App, env.ApplyOptions{Progress: w, Getenv: o.Getenv}); err != nil {
		return err
	}
	notef(w, "Removed %s\n", o.App)
	return nil
}
