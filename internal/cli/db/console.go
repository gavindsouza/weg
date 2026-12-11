package db

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

// ConsoleOptions holds what db console runs with.
type ConsoleOptions struct {
	IO     *iostreams.IOStreams
	Runner run.Runner
	Getenv func(string) string

	Site string
	URL  string
}

const consoleLong = `Open the site's database shell.

The shell is Frappe's db-console, run in the bench's own Python with the
terminal handed over to it: Ctrl-C reaches the shell, not weg. weg exits
with the shell's status.

Local only: --url is refused with exit code 2.

Examples:
  weg db console
  weg db console --site dev.localhost`

// NewCmdConsole returns the db console command. runF replaces the run, for
// tests of the flags; nil opens the shell.
func NewCmdConsole(f *cmdutil.Factory, runF func(*ConsoleOptions) error) *cobra.Command {
	opts := &ConsoleOptions{IO: f.IOStreams, Runner: f.Runner, Getenv: f.Getenv}
	cmd := &cobra.Command{
		Use:   "console",
		Short: "Open the site's database shell",
		Long:  consoleLong,
		Args:  cmdutil.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if runF != nil {
				return runF(opts)
			}
			return runConsole(cmd.Context(), opts)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&opts.Site, "site", "", "Site of the local bench (default: WEG_SITE, then the project's default site)")
	fl.StringVar(&opts.URL, "url", "", "Refused: db console is local only")
	return cmd
}

func runConsole(ctx context.Context, o *ConsoleOptions) error {
	if err := refuseURL("db console", o.URL); err != nil {
		return err
	}
	bench, p, err := frappe.ResolveBench(".")
	if err != nil {
		return err
	}
	site, err := frappe.ResolveSite(p, bench, o.Site, o.Getenv)
	if err != nil {
		return err
	}
	cmd, err := frappe.BenchCommand("", bench.Dir, frappe.BenchArgs(site, []string{"db-console"}))
	if err != nil {
		return err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = o.IO.In, o.IO.Out, o.IO.ErrOut
	cmd.Foreground = true
	return frappe.ExitStatus(o.Runner.Run(ctx, cmd))
}
