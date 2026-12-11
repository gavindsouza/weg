package shell

import (
	"context"
	"errors"
	"os"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

// ExecOptions holds what exec runs with.
type ExecOptions struct {
	IO     *iostreams.IOStreams
	Runner run.Runner
	Getenv func(string) string

	Site string
	Argv []string
}

const execLong = `Run any program in the bench's environment.

The program runs from the current directory, behind devbox when the bench
has a devbox.json, with FRAPPE_BENCH_ROOT set to the bench and FRAPPE_SITE to
the site when one is chosen (--site, WEG_SITE, then the project's default).
Arguments reach the program byte for byte. The terminal is handed to it, so
Ctrl-C reaches it, and weg exits with its status.

Frappe's own commands have their own entry point: use weg bench.

Examples:
  weg exec -- ls sites
  weg exec --site dev.localhost -- python -c "import frappe"
  weg exec -- sh -c 'echo "$FRAPPE_SITE"'`

// NewCmdExec returns the exec command. runF replaces the run, for tests of
// the arguments; nil runs the program.
func NewCmdExec(f *cmdutil.Factory, runF func(*ExecOptions) error) *cobra.Command {
	opts := &ExecOptions{IO: f.IOStreams, Runner: f.Runner, Getenv: f.Getenv}
	cmd := &cobra.Command{
		Use:   "exec [--site S] -- <command> [args...]",
		Short: "Run a command in the bench environment",
		Long:  execLong,
		Args:  cmdutil.MinimumArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Argv = args
			if runF != nil {
				return runF(opts)
			}
			return runExec(cmd.Context(), opts)
		},
	}
	cmd.Flags().SetInterspersed(false)
	cmd.Flags().StringVar(&opts.Site, "site", "", "Site for FRAPPE_SITE (default: WEG_SITE, then the project's default)")
	return cmd
}

func runExec(ctx context.Context, o *ExecOptions) error {
	bench, p, err := frappe.ResolveBench(".")
	if err != nil {
		return err
	}
	// The site is optional: a command that needs none runs without one.
	site, err := frappe.ResolveSite(p, bench, o.Site, o.Getenv)
	if err != nil {
		if !isNoSite(err) {
			return err
		}
		site = ""
	}
	cwd, err := os.Getwd()
	if err != nil {
		return errs.Failure(errs.CodeFailure, "find the current directory", err)
	}
	env := []string{"FRAPPE_BENCH_ROOT=" + bench.Dir}
	if site != "" {
		env = append(env, "FRAPPE_SITE="+site)
	}
	cmd, err := frappe.EnvCommand("", bench, o.Argv, cwd, env)
	if err != nil {
		return err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = o.IO.In, o.IO.Out, o.IO.ErrOut
	cmd.Foreground = true
	err = o.Runner.Run(ctx, cmd)
	if run.IsNotFound(err) {
		return errs.Failure(errs.CodeNotFound, "command not found: "+o.Argv[0], err)
	}
	return frappe.ExitStatus(err)
}

// isNoSite reports whether err is the resolver's "no site chosen" error, not a named site that is missing.
func isNoSite(err error) bool {
	var e *errs.Error
	return errors.As(err, &e) && e.Code == errs.CodeNoSite
}
