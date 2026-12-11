package cmdutil

import "github.com/gavindsouza/weg/internal/iostreams"

// PlanStreams returns a copy of ios whose standard output is its standard
// error, so a reconcile run inside another command prints its plan as
// progress and leaves standard output to that command's own result.
func PlanStreams(ios *iostreams.IOStreams) *iostreams.IOStreams {
	c := *ios
	c.Out = ios.ErrOut
	c.SetStdoutTTY(ios.IsStderrTTY())
	c.SetColorEnabled(ios.ColorEnabled() && ios.IsStderrTTY())
	return &c
}
