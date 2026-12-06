/*
Copyright © 2025 Gavin <me@gavv.in>
*/

package push

import (
	"fmt"
	"time"

	"github.com/gavindsouza/weg/internal/creds"
	"github.com/gavindsouza/weg/internal/remote/progress"
	"github.com/gavindsouza/weg/internal/run"
)

// Options are the inputs of a push.
type Options struct {
	// Dir is where to look for the export; "" is the current directory.
	Dir string
	// DryRun plans the push and writes nothing. AllowDelete authorizes every
	// deletion without asking. Force sends edits over site changes, never
	// deletions.
	DryRun, AllowDelete, Force bool
	// Confirm asks the person running the push a yes or no question. Nil
	// means no person can answer.
	Confirm func(question string) (bool, error)
	// Events receives the push's progress; nil drops it.
	Events progress.Sink
	// Runner starts git.
	Runner run.Runner
	// Creds resolves the export's credentials; nil means creds.Default,
	// whose notice becomes a warning.
	Creds *creds.Manager
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// reporter sends a push's progress to its Sink.
type reporter struct{ sink progress.Sink }

func newReporter(sink progress.Sink) reporter {
	if sink == nil {
		sink = progress.Discard
	}
	return reporter{sink: sink}
}

func (r reporter) step(format string, args ...any) {
	r.sink.Event(progress.Event{Kind: progress.EventStep, Text: fmt.Sprintf(format, args...)})
}

func (r reporter) note(format string, args ...any) {
	r.sink.Event(progress.Event{Kind: progress.EventNote, Text: fmt.Sprintf(format, args...)})
}

func (r reporter) warn(format string, args ...any) {
	r.sink.Event(progress.Event{Kind: progress.EventWarn, Text: fmt.Sprintf(format, args...)})
}

// credentials returns opts.Creds, or the process's Manager reporting its
// notice as a warning.
func (o Options) credentials(r reporter) *creds.Manager {
	if o.Creds != nil {
		return o.Creds
	}
	return creds.Default(func(line string) { r.warn("%s", line) })
}
