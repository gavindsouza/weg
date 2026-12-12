// Package project holds the commands that create or adopt a project: new
// and init.
package project

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	clienv "github.com/gavindsouza/weg/internal/cli/env"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/result"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/toolchain"
)

// setup is what new and init share: the streams and runner, and the
// toolchain step and reconcile that build the environment.
type setup struct {
	IO      *iostreams.IOStreams
	Runner  run.Runner
	Chatter func() cmdutil.Chatter

	// toolEnv is what the toolchain check and install read; setenv puts
	// weg's tool directory on PATH after an install.
	toolEnv toolchain.Env
	setenv  func(string, string) error
}

func newSetup(f *cmdutil.Factory) setup {
	toolEnv := toolchain.DefaultEnv()
	if f.Getenv != nil {
		toolEnv.Getenv = f.Getenv
	}
	return setup{IO: f.IOStreams, Runner: f.Runner, Chatter: f.Chatter, toolEnv: toolEnv, setenv: os.Setenv}
}

// build installs the tools checkTools returned and runs the reconcile weg
// sync runs on the project at dir, with its plan and progress on stderr.
func (o *setup) build(ctx context.Context, dir string, missing []toolchain.Tool) error {
	if err := o.installTools(ctx, missing); err != nil {
		return err
	}
	b, err := env.Open(dir)
	if err != nil {
		return err
	}
	return clienv.Reconcile(ctx, &clienv.SyncOptions{IO: planStreams(o.IO), Runner: o.Runner, Chatter: o.Chatter}, b)
}

// report runs fn under the interrupt context, prints its result under
// --json or --jq, and reports an error in the JSON shape when that is
// asked for.
func report[T any](cmd *cobra.Command, ios *iostreams.IOStreams, out result.Options,
	fn func(context.Context) (T, error),
) error {
	asJSON := out.JSON || out.JQ != ""
	ctx, stop := cmdutil.InterruptContext(cmd.Context())
	defer stop()
	res, err := fn(ctx)
	err = cmdutil.Interrupted(ctx, err)
	if err == nil && asJSON {
		err = result.Write(ios, res, out)
	}
	return cmdutil.JSONError(cmd, ios, asJSON, err)
}

// askFrappe returns the Frappe major the user names when ask is set, or
// the newest supported one.
func askFrappe(ios *iostreams.IOStreams, ask bool) (int, error) {
	supported := compat.Supported()
	answer := strconv.Itoa(slices.Max(supported))
	if ask {
		var err error
		if answer, err = ios.Input("Frappe version ("+joinInts(supported, ", ")+")", answer, "frappe"); err != nil {
			return 0, err
		}
	}
	major, err := compat.ParseMajor(answer)
	if err != nil {
		return 0, err
	}
	if _, err := compat.Lookup(major); err != nil {
		return 0, err
	}
	return major, nil
}

// progress returns where progress and notes go: standard error, or
// nowhere under -q.
func progress(ios *iostreams.IOStreams, chatter func() cmdutil.Chatter) io.Writer {
	if chatter != nil && chatter().Quiet {
		return nil
	}
	return ios.ErrOut
}

// notef writes one note to w, a writer from progress.
func notef(w io.Writer, format string, args ...any) {
	if w != nil {
		_, _ = fmt.Fprintf(w, format, args...)
	}
}

// planStreams returns a copy of ios whose standard output is its standard
// error, so a reconcile run inside another command prints its plan as
// progress and leaves standard output to that command's own result.
func planStreams(ios *iostreams.IOStreams) *iostreams.IOStreams {
	c := *ios
	c.Out = ios.ErrOut
	c.SetStdoutTTY(ios.IsStderrTTY())
	c.SetColorEnabled(ios.ColorEnabled() && ios.IsStderrTTY())
	return &c
}
