package remote

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/remote/progress"
)

// Prefixes of the events the stderr sink marks.
const (
	noteSymbol = "→"
	warnSymbol = "⚠"
	failSymbol = "✗"
)

// stderrSink renders a remote engine's progress on ErrOut, so stdout
// carries only data.
type stderrSink struct {
	ios     *iostreams.IOStreams
	chatter cmdutil.Chatter
	// counting is set while a counter line is on screen without its newline.
	counting bool
}

// newStderrSink returns a Sink that renders events on ios.ErrOut, as much
// of them as chatter allows: quiet keeps only failures, JSON drops notes,
// and a counter is drawn only on a terminal.
func newStderrSink(ios *iostreams.IOStreams, chatter cmdutil.Chatter) *stderrSink {
	return &stderrSink{ios: ios, chatter: chatter}
}

func (s *stderrSink) shown(kind progress.EventKind) bool {
	switch kind {
	case progress.EventFail:
		return true
	case progress.EventStep, progress.EventWarn:
		return !s.chatter.Quiet
	case progress.EventNote:
		return !s.chatter.Quiet && !s.chatter.JSON
	case progress.EventCount:
		return !s.chatter.Quiet && s.ios.IsStderrTTY()
	}
	return false
}

// Event renders ev.
func (s *stderrSink) Event(ev progress.Event) {
	if !s.shown(ev.Kind) {
		return
	}
	var line string
	if s.counting && ev.Kind != progress.EventCount {
		line = "\n"
		s.counting = false
	}
	switch ev.Kind {
	case progress.EventStep:
		line += ev.Text + "\n"
	case progress.EventNote:
		line += fmt.Sprintf("%s %s\n", noteSymbol, ev.Text)
	case progress.EventWarn:
		line += fmt.Sprintf("%s %s\n", warnSymbol, ev.Text)
	case progress.EventFail:
		line += fmt.Sprintf("%s %s\n", failSymbol, ev.Text)
	case progress.EventCount:
		line += fmt.Sprintf("\r  %d %s", ev.N, ev.Text)
		s.counting = true
	}
	// Progress is best effort: a stderr that cannot be written to must not
	// fail the run whose progress it is.
	_, _ = io.WriteString(s.ios.ErrOut, line)
}

// warn renders text as a warning. A credentials Manager's notice goes
// here, so it reads as the engine's own warnings do.
func (s *stderrSink) warn(text string) {
	s.Event(progress.Event{Kind: progress.EventWarn, Text: text})
}

// step renders text as a progress line.
func (s *stderrSink) step(text string) {
	s.Event(progress.Event{Kind: progress.EventStep, Text: text})
}

// note renders text as a status note.
func (s *stderrSink) note(text string) {
	s.Event(progress.Event{Kind: progress.EventNote, Text: text})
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
