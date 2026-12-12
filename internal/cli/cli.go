package cli

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/cli/root"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/toolchain"
)

// Main runs weg and returns the process exit code.
func Main() int {
	// A failure only means weg's tool directory is not on PATH; the
	// tools it finds elsewhere still work and doctor reports the rest.
	_ = toolchain.PrependPath(os.Getenv, os.Setenv)
	return execute(NewFactory(), os.Args[1:])
}

// execute runs the root command built from f on args and returns the exit
// status.
func execute(f *cmdutil.Factory, args []string) int {
	r := root.NewCmdRoot(f)
	r.SetArgs(args)
	c, err := r.ExecuteC()
	if c == nil {
		c = r
	}
	return report(f.IOStreams, c, err)
}

// report prints err on standard error and returns the exit status it maps
// to. cobra's own command-line errors become usage errors first. A command
// that already printed its error, as JSON, sets SilenceErrors; the root
// sets it for cobra's sake alone, so it never hides an error here.
func report(ios *iostreams.IOStreams, c *cobra.Command, err error) int {
	if err == nil {
		return errs.ExitOK
	}
	err = root.UsageError(err)
	if c != nil && c.HasParent() && c.SilenceErrors {
		return errs.ExitCode(err)
	}
	// Nothing is left to report a failed write to standard error to.
	_, _ = fmt.Fprintf(ios.ErrOut, "Error: %s\n", err.Error())
	var e *errs.Error
	if errors.As(err, &e) && e.Hint != "" {
		_, _ = fmt.Fprintf(ios.ErrOut, "Hint: %s\n", e.Hint)
	}
	return errs.ExitCode(err)
}
