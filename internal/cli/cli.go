package cli

import (
	"encoding/json"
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
// to. cobra's own command-line errors become usage errors first. When the
// command that ran was asked for JSON, the error is the one JSON error
// shape and nothing else; otherwise it is text with its hint. A failed
// write to standard error is ignored: nothing is left to report it to.
func report(ios *iostreams.IOStreams, c *cobra.Command, err error) int {
	if err == nil {
		return errs.ExitOK
	}
	err = root.UsageError(err)
	if c != nil && wantsJSON(c) {
		if b, merr := json.MarshalIndent(errs.ToPayload(err), "", "  "); merr == nil {
			_, _ = ios.ErrOut.Write(append(b, '\n'))
		}
		return errs.ExitCode(err)
	}
	_, _ = fmt.Fprintf(ios.ErrOut, "Error: %s\n", err.Error())
	var e *errs.Error
	if errors.As(err, &e) && e.Hint != "" {
		_, _ = fmt.Fprintf(ios.ErrOut, "Hint: %s\n", e.Hint)
	}
	return errs.ExitCode(err)
}

// wantsJSON reports whether c was run with --json, or with --jq, which
// implies it.
func wantsJSON(c *cobra.Command) bool {
	if fl := c.Flags().Lookup("json"); fl != nil && fl.Value.String() == "true" {
		return true
	}
	fl := c.Flags().Lookup("jq")
	return fl != nil && fl.Value.String() != ""
}
