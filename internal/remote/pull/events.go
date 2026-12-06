package pull

import (
	"fmt"

	"github.com/gavindsouza/weg/internal/remote/gitx"
)

// EventKind says what an Event reports, and so how a Sink renders it.
type EventKind int

const (
	// EventStep is a progress or summary line.
	EventStep EventKind = iota
	// EventNote is a status note, such as the site being connected to.
	EventNote
	// EventWarn reports something the run worked around or left alone.
	EventWarn
	// EventFail reports something that failed while the run went on.
	EventFail
	// EventCount is a running counter: N things of the kind Text names.
	EventCount
)

// Event is one piece of progress a clone or pull reports.
type Event struct {
	Kind EventKind
	Text string
	N    int
}

// Sink receives the progress of a clone or pull. Clone and pull emit one
// event at a time: the only concurrent emitter, the version-fetch counter,
// emits under the mutex that guards its counts. So a Sink need not be safe
// for use from several goroutines.
type Sink interface {
	Event(ev Event)
}

// Prompter asks the person running a clone for a line of input.
type Prompter interface {
	Line(prompt string) (string, error)
}

// discard is the Sink used when the caller passes none.
type discard struct{}

func (discard) Event(Event) {}

// engine carries what the clone and pull steps report through, and the git
// they run.
type engine struct {
	events Sink
	git    gitx.Git
	writer writerKind // how a history replay records its commits
}

// newEngine returns an engine reporting to events, or to nothing when
// events is nil.
func newEngine(events Sink) *engine {
	if events == nil {
		events = discard{}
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
