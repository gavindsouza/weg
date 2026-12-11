package pull

import (
	"fmt"

	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/remote/progress"
)

// The progress types, under the names clone and pull callers use.
type (
	// EventKind says what an Event reports.
	EventKind = progress.EventKind
	// Event is one piece of progress a clone or pull reports.
	Event = progress.Event
	// Sink receives the progress of a clone or pull.
	Sink = progress.Sink
)

// The event kinds, under the names clone and pull callers use.
const (
	EventStep  = progress.EventStep
	EventNote  = progress.EventNote
	EventWarn  = progress.EventWarn
	EventFail  = progress.EventFail
	EventCount = progress.EventCount
)

// Prompter asks the person running a clone for a line of input.
type Prompter interface {
	Line(prompt string) (string, error)
}

// engine carries what the clone and pull steps report through, and the git
// they run.
type engine struct {
	events Sink
	git    gitx.Git
}

// newEngine returns an engine reporting to events, or to nothing when
// events is nil.
func newEngine(events Sink) *engine {
	if events == nil {
		events = progress.Discard
	}
	return &engine{events: events}
}

func (e *engine) step(format string, args ...any) {
	e.events.Event(Event{Kind: EventStep, Text: fmt.Sprintf(format, args...)})
}

func (e *engine) note(format string, args ...any) {
	e.events.Event(Event{Kind: EventNote, Text: fmt.Sprintf(format, args...)})
}

func (e *engine) warn(format string, args ...any) {
	e.events.Event(Event{Kind: EventWarn, Text: fmt.Sprintf(format, args...)})
}

func (e *engine) fail(format string, args ...any) {
	e.events.Event(Event{Kind: EventFail, Text: fmt.Sprintf(format, args...)})
}

func (e *engine) count(text string, n int) {
	e.events.Event(Event{Kind: EventCount, Text: text, N: n})
}
