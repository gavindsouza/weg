package remote

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/output"
	"github.com/gavindsouza/weg/internal/remote/pull"
)

// Prefixes of the events the stderr sink marks.
const (
	noteSymbol = "→"
	warnSymbol = "⚠"
	failSymbol = "✗"
)

// stderrSink renders clone and pull progress on ErrOut, so stdout carries
// only data.
type stderrSink struct {
	ios *iostreams.IOStreams
	// counting is set while a counter line is on screen without its newline.
	counting bool
}

// newStderrSink returns a Sink that renders events on ios.ErrOut, following
// the verbosity and format the legacy output flags set.
func newStderrSink(ios *iostreams.IOStreams) pull.Sink {
	return &stderrSink{ios: ios}
}

func (s *stderrSink) shown(kind pull.EventKind) bool {
	switch kind {
	case pull.EventFail:
		return true
	case pull.EventStep, pull.EventWarn:
		return output.Level >= output.VerbosityNormal
	case pull.EventNote:
		return output.Level >= output.VerbosityNormal && output.EffectiveFormat() != output.FormatJSON
	case pull.EventCount:
		return output.Level >= output.VerbosityNormal && s.ios.IsStderrTTY()
	}
	return false
}

func (s *stderrSink) Event(ev pull.Event) {
	if !s.shown(ev.Kind) {
		return
	}
	w := s.ios.ErrOut
	if s.counting && ev.Kind != pull.EventCount {
		fmt.Fprintln(w)
		s.counting = false
	}
	switch ev.Kind {
	case pull.EventStep:
		fmt.Fprintln(w, ev.Text)
	case pull.EventNote:
		fmt.Fprintf(w, "%s %s\n", noteSymbol, ev.Text)
	case pull.EventWarn:
		fmt.Fprintf(w, "%s %s\n", warnSymbol, ev.Text)
	case pull.EventFail:
		fmt.Fprintf(w, "%s %s\n", failSymbol, ev.Text)
	case pull.EventCount:
		fmt.Fprintf(w, "\r  %d %s", ev.N, ev.Text)
		s.counting = true
	}
}

// stdinPrompter reads clone's answers from ios.In and asks on ios.ErrOut.
// Unlike iostreams.Input it does not refuse off a terminal: piped answers
// are read, and with no input every answer is empty.
type stdinPrompter struct {
	in     *bufio.Reader
	errOut io.Writer
}

func newStdinPrompter(ios *iostreams.IOStreams) *stdinPrompter {
	return &stdinPrompter{in: bufio.NewReader(ios.In), errOut: ios.ErrOut}
}

// Line asks prompt and returns the trimmed answer, or what was read before
// the input ended.
func (p *stdinPrompter) Line(prompt string) (string, error) {
	if _, err := fmt.Fprint(p.errOut, prompt); err != nil {
		return "", fmt.Errorf("write prompt: %w", err)
	}
	line, err := p.in.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read answer: %w", err)
	}
	return strings.TrimSpace(line), nil
}
