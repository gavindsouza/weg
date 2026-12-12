// Package project holds the commands that create a project: new.
package project

import (
	"fmt"
	"io"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/iostreams"
)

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
