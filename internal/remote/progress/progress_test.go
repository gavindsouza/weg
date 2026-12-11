/*
Copyright © 2025 Gavin <me@gavv.in>
*/

package progress

import (
	"slices"
	"testing"
)

type recorder struct{ got []Event }

func (r *recorder) Event(ev Event) { r.got = append(r.got, ev) }

func TestDiscardDropsEvents(t *testing.T) {
	// Every kind goes in; nothing may panic or come back out.
	for _, k := range []EventKind{EventStep, EventNote, EventWarn, EventFail, EventCount} {
		Discard.Event(Event{Kind: k, Text: "x", N: 1})
	}
}

func TestKindsAreDistinct(t *testing.T) {
	kinds := []EventKind{EventStep, EventNote, EventWarn, EventFail, EventCount}
	sorted := slices.Sorted(slices.Values(kinds))
	if got := slices.Compact(slices.Clone(sorted)); len(got) != len(kinds) {
		t.Fatalf("kinds repeat: %v", kinds)
	}
}

func TestSinkReceivesEventsInOrder(t *testing.T) {
	r := &recorder{}
	var s Sink = r
	s.Event(Event{Kind: EventNote, Text: "a"})
	s.Event(Event{Kind: EventCount, Text: "docs", N: 3})
	if len(r.got) != 2 || r.got[0].Kind != EventNote || r.got[1].N != 3 {
		t.Fatalf("got %+v", r.got)
	}
}
