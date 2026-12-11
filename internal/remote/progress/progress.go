/*
Copyright © 2025 Gavin <me@gavv.in>
*/

// Package progress holds the events a remote engine reports while it runs,
// for the command to render.
package progress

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

// Event is one piece of progress a remote engine reports.
type Event struct {
	Kind EventKind
	Text string
	N    int
}

// Sink receives the progress of a remote engine. Clone and pull emit one
// event at a time: the only concurrent emitter, the version-fetch counter,
// emits under the mutex that guards its counts. So a Sink need not be safe
// for use from several goroutines.
type Sink interface {
	Event(ev Event)
}

// Discard is a Sink that drops every event.
var Discard Sink = discard{}

type discard struct{}

func (discard) Event(Event) {}
