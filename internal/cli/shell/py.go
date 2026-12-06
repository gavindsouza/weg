package shell

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

// PyOptions holds what py runs with.
type PyOptions struct {
	IO     *iostreams.IOStreams
	Runner run.Runner
	Getenv func(string) string

	// Code is the -c text; File is the argument, "-" for standard input.
	Code  string
	File  string
	Flags cmdutil.TargetFlags
	// URL is refused: py runs on a local bench only.
	URL string
}

const pyLong = `Run Python on the local bench's site, with frappe connected.

The code comes from -c, from a file, or from standard input: a file
argument is read as the script, "-" or no argument with a pipe reads
standard input. Positional inline code is not accepted; use -c.

The code runs in the bench's Python, behind devbox when the bench has a
devbox.json, as --user (default Administrator). Changes are committed when
the code finishes without an exception and rolled back when it raises.

Everything the code prints is the command's output: print goes to stdout,
warnings and logging to stderr. weg's own notes never use stdout.

Local only: --url is refused with exit code 2.

Exit codes: 0 on success; 1 when the code or Frappe raised, which prints the
exception's type and message and, with --debug, the traceback; 2 on a usage
error; 130 when interrupted.

Examples:
  weg py -c 'print(frappe.db.count("User"))'
  weg py script.py
  echo 'print(frappe.local.site)' | weg py -
  weg py --site dev.localhost -c 'print(frappe.get_all("User", pluck="name"))'`

// NewCmdPy returns the py command. runF replaces the run, for tests of the
// arguments; nil runs the code.
func NewCmdPy(f *cmdutil.Factory, runF func(*PyOptions) error) *cobra.Command {
	opts := &PyOptions{IO: f.IOStreams, Runner: f.Runner, Getenv: f.Getenv}
	cmd := &cobra.Command{
		Use:   "py [file|-] [-c code]",
		Short: "Run Python with frappe connected to the site",
		Long:  pyLong,
		Args:  cmdutil.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				opts.File = args[0]
			}
			if runF != nil {
				return runF(opts)
			}
			return runPy(cmd.Context(), opts)
		},
	}
	fl := cmd.Flags()
	fl.StringVarP(&opts.Code, "code", "c", "", "Run this code instead of a file")
	opts.Flags.AddLocal(cmd)
	fl.StringVar(&opts.URL, "url", "", "Refused: py is local only")
	return cmd
}

// source returns the code to run and the name tracebacks give it.
func (o *PyOptions) source() (code, filename string, err error) {
	hint := "weg bench console"
	switch {
	case o.Code != "" && o.File != "":
		return "", "", errs.Usage(errs.CodeUsage, "give -c or a file, not both")
	case o.Code != "":
		code, filename = o.Code, "<string>"
	case o.File == "-" || (o.File == "" && !o.IO.IsStdinTTY()):
		b, rerr := io.ReadAll(o.IO.In)
		if rerr != nil {
			return "", "", errs.Failure(errs.CodeFailure, "read the code from standard input", rerr)
		}
		code, filename = string(b), "<stdin>"
	case o.File == "":
		return "", "", errs.Usage(errs.CodeUsage, "no code to run: give -c, a file, or pipe code in").WithHint(hint)
	default:
		b, rerr := os.ReadFile(o.File)
		if rerr != nil {
			return "", "", errs.Failure(errs.CodeFailure, "read "+o.File, rerr)
		}
		code, filename = string(b), o.File
	}
	if strings.TrimSpace(code) == "" {
		return "", "", errs.Usage(errs.CodeUsage, "no code to run").WithHint(hint)
	}
	return code, filename, nil
}

func runPy(ctx context.Context, o *PyOptions) error {
	if o.URL != "" {
		return errs.Usage(errs.CodeUsage, "py is local only; --url targets a remote site, which cannot run Python")
	}
	code, filename, err := o.source()
	if err != nil {
		return err
	}
	ctx, stop := cmdutil.InterruptContext(ctx)
	defer stop()
	bench, p, err := frappe.ResolveBench(".")
	if err != nil {
		return err
	}
	site, err := frappe.ResolveSite(p, bench, o.Flags.Site, o.Getenv)
	if err != nil {
		return err
	}
	c := &frappe.Client{
		Bench: bench, Site: site, User: o.Flags.User, Runner: o.Runner,
		Stdout: o.IO.Out, Stderr: o.IO.ErrOut,
	}
	if err := c.Eval(ctx, code, filename); err != nil {
		if tb := frappe.Traceback(err); tb != "" && o.Flags.Debug {
			_, _ = fmt.Fprintln(o.IO.ErrOut, tb)
		}
		return err
	}
	return nil
}
