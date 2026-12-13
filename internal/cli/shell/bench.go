package shell

import (
	"context"
	"errors"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

// BenchOptions holds what the bench passthrough runs with.
type BenchOptions struct {
	IO     *iostreams.IOStreams
	Runner run.Runner
	Getenv func(string) string

	Args []string
}

const benchLong = `Run one of Frappe's own commands in the bench's Python.

Everything after bench goes to Frappe unchanged, flags included. The command
runs in the bench's own environment, behind devbox when the bench has a
devbox.json. A command that acts on one site (migrate, console, backup and
so on) gets the site from WEG_SITE or the project's default unless you pass
--site yourself. The terminal is handed to the command, so Ctrl-C reaches it,
and weg exits with the command's status.

Examples:
  weg bench migrate
  weg bench --site dev.localhost console
  weg bench list-apps
  weg bench frappe --help`

// NewCmdBench returns the bench passthrough. runF replaces the run, for
// tests of the arguments; nil runs the command.
func NewCmdBench(f *cmdutil.Factory, runF func(*BenchOptions) error) *cobra.Command {
	opts := &BenchOptions{IO: f.IOStreams, Runner: f.Runner, Getenv: f.Getenv}
	cmd := &cobra.Command{
		Use:   "bench <command> [args...]",
		Short: "Run Frappe's bench commands",
		Long:  benchLong,
		// Flag parsing is off so the arguments reach Frappe verbatim; a
		// bare --help therefore needs handling here.
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
				return cmd.Help()
			}
			if len(args) > 0 && args[0] == "--" {
				args = args[1:]
			}
			if len(args) == 0 {
				return cmd.Help()
			}
			opts.Args = args
			if runF != nil {
				return runF(opts)
			}
			return runBench(cmd.Context(), opts)
		},
	}
	return cmd
}

func runBench(ctx context.Context, o *BenchOptions) error {
	bench, p, err := frappe.ResolveBench(".")
	if err != nil {
		return err
	}
	// Without a site the arguments pass unchanged: not every command acts
	// on one.
	site, err := frappe.ResolveSite(p, bench, "", o.Getenv)
	if err != nil {
		var e *errs.Error
		if !errors.As(err, &e) || e.Code != errs.CodeNoSite {
			return err
		}
		site = ""
	}
	cmd, err := frappe.BenchCommand("", bench.Dir, frappe.BenchArgs(site, o.Args))
	if err != nil {
		return err
	}
	// Frappe's bench_helper reads FRAPPE_SITE when no --site is given, so
	// commands outside frappe.BenchArgs' list still act on the chosen site.
	// An explicit --site in the arguments wins.
	if site != "" {
		cmd.Env = append(cmd.Env, "FRAPPE_SITE="+site)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = o.IO.In, o.IO.Out, o.IO.ErrOut
	cmd.Foreground = true
	return frappe.ExitStatus(o.Runner.Run(ctx, cmd))
}
