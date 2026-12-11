package pull

import (
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/run"
)

// recorder is a Sink that keeps every event it receives.
type recorder struct {
	events []Event
}

func (r *recorder) Event(ev Event) { r.events = append(r.events, ev) }

// texts returns the text of every recorded event of the given kind.
func (r *recorder) texts(kind EventKind) []string {
	var out []string
	for _, ev := range r.events {
		if ev.Kind == kind {
			out = append(out, ev.Text)
		}
	}
	return out
}

// has reports whether an event of the given kind contains substr.
func (r *recorder) has(kind EventKind, substr string) bool {
	for _, text := range r.texts(kind) {
		if strings.Contains(text, substr) {
			return true
		}
	}
	return false
}

// newTestEngine returns an engine that records its events and runs real git.
func newTestEngine(t *testing.T) *engine {
	t.Helper()
	return &engine{events: &recorder{}, git: gitx.New(run.Exec{})}
}

// recorded returns the events an engine from newTestEngine recorded.
func recorded(t *testing.T, e *engine) *recorder {
	t.Helper()
	rec, ok := e.events.(*recorder)
	if !ok {
		t.Fatalf("engine events are %T, not a recorder", e.events)
	}
	return rec
}

// An engine made without a Sink reports to nothing rather than failing.
func TestNewEngineWithoutSinkDiscards(t *testing.T) {
	e := newEngine(nil)
	e.step("step %d", 1)
	e.note("note\n")
	e.warn("warn")
	e.fail("fail")
	e.count("fetched version records", 3)
}

// Each helper emits its kind, with the text formatted as the legacy output
// functions formatted it, trailing newline included.
func TestEngineEmitsTypedEvents(t *testing.T) {
	e := newTestEngine(t)
	e.step("Removed %d files the site no longer has:", 2)
	e.note("Connecting to %s...\n", "http://site")
	e.warn("  - %s", "a.json")
	e.fail("Failed to write %s: %v", "Greet", "denied")
	e.count("fetched version records", 42)

	want := []Event{
		{Kind: EventStep, Text: "Removed 2 files the site no longer has:"},
		{Kind: EventNote, Text: "Connecting to http://site...\n"},
		{Kind: EventWarn, Text: "  - a.json"},
		{Kind: EventFail, Text: "Failed to write Greet: denied"},
		{Kind: EventCount, Text: "fetched version records", N: 42},
	}
	got := recorded(t, e).events
	if len(got) != len(want) {
		t.Fatalf("events = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
