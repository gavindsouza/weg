// Package site holds the site command group: new, list, use, install-app,
// uninstall-app, backup, restore, drop and browse.
package site

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

// common is what every site command holds.
type common struct {
	IO      *iostreams.IOStreams
	Runner  run.Runner
	Getenv  func(string) string
	Chatter func() cmdutil.Chatter
}

func newCommon(f *cmdutil.Factory) common {
	return common{IO: f.IOStreams, Runner: f.Runner, Getenv: f.Getenv, Chatter: f.Chatter}
}

// progress returns where progress and notes go: standard error, or
// nowhere under -q.
func (c common) progress() io.Writer {
	if c.Chatter != nil && c.Chatter().Quiet {
		return nil
	}
	return c.IO.ErrOut
}

// notef writes one note to w, a writer from progress.
func notef(w io.Writer, format string, args ...any) {
	if w != nil {
		_, _ = fmt.Fprintf(w, format, args...)
	}
}

// writeLine writes one line of data to w.
func writeLine(w io.Writer, line string) error {
	if _, err := fmt.Fprintln(w, line); err != nil {
		return errs.Failure(errs.CodeFailure, "write the output", err)
	}
	return nil
}

// applyOptions is what the env functions run with.
func (c common) applyOptions() env.ApplyOptions {
	return env.ApplyOptions{Progress: c.progress(), Getenv: c.Getenv}
}

// execute runs fn under Ctrl-C handling and reports its error the way the
// command's output mode wants.
func (c common) execute(cmd *cobra.Command, asJSON bool, fn func(ctx context.Context) error) error {
	ctx, stop := cmdutil.InterruptContext(cmd.Context())
	defer stop()
	return cmdutil.JSONError(cmd, c.IO, asJSON, cmdutil.Interrupted(ctx, fn(ctx)))
}

// NewCmdSite returns the site command group.
func NewCmdSite(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "site",
		Short: "Manage the sites of the bench",
		Long: `Create, list, change and drop the sites of the bench, and back them up.

A command that takes an optional site uses, in order, the argument,
WEG_SITE, the site marked default in weg.toml, and the only site there is.

Examples:
  weg site list
  weg site new shop.localhost --apps erpnext
  weg site backup
  weg site drop shop.localhost --destroy`,
	}
	cmd.AddCommand(
		NewCmdNew(f, nil),
		NewCmdList(f, nil),
		NewCmdUse(f, nil),
		NewCmdInstallApp(f, nil),
		NewCmdUninstallApp(f, nil),
		NewCmdBackup(f, nil),
		NewCmdRestore(f, nil),
		NewCmdDrop(f, nil),
		NewCmdBrowse(f, nil),
	)
	return cmd
}
