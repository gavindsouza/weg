package remote

import (
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/output"
	"github.com/gavindsouza/weg/internal/remote/pull"
)

// setOutput sets the legacy verbosity and format for one test.
func setOutput(t *testing.T, level output.Verbosity, format output.Format) {
	t.Helper()
	prevLevel, prevFormat := output.Level, output.CurrentFormat
	output.Level, output.CurrentFormat = level, format
	t.Cleanup(func() { output.Level, output.CurrentFormat = prevLevel, prevFormat })
}

// Every event lands on stderr, marked as the legacy output functions marked
// it, and nothing reaches stdout.
func TestStderrSinkWritesOnlyToErrOut(t *testing.T) {
	setOutput(t, output.VerbosityNormal, output.FormatPlain)
	ios, _, out, errOut := iostreams.Test()
	sink := newStderrSink(ios)
	sink.Event(pull.Event{Kind: pull.EventStep, Text: "Connected"})
	sink.Event(pull.Event{Kind: pull.EventNote, Text: "Connecting to http://site...\n"})
	sink.Event(pull.Event{Kind: pull.EventWarn, Text: "Kept 1 files"})
	sink.Event(pull.Event{Kind: pull.EventFail, Text: "Failed to write Greet"})

	if out.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", out.String())
	}
	want := "Connected\n→ Connecting to http://site...\n\n⚠ Kept 1 files\n✗ Failed to write Greet\n"
	if got := errOut.String(); got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
}

// A note is hidden in JSON mode, as Infof hid it.
func TestStderrSinkHidesNotesInJSON(t *testing.T) {
	setOutput(t, output.VerbosityNormal, output.FormatJSON)
	ios, _, _, errOut := iostreams.Test()
	sink := newStderrSink(ios)
	sink.Event(pull.Event{Kind: pull.EventNote, Text: "Connecting..."})
	sink.Event(pull.Event{Kind: pull.EventStep, Text: "Connected"})
	if got := errOut.String(); got != "Connected\n" {
		t.Errorf("stderr = %q, want only the step", got)
	}
}

// Quiet mode drops progress but keeps failures.
func TestStderrSinkQuietKeepsFailures(t *testing.T) {
	setOutput(t, output.VerbosityQuiet, output.FormatPlain)
	ios, _, out, errOut := iostreams.Test()
	ios.SetStderrTTY(true)
	sink := newStderrSink(ios)
	sink.Event(pull.Event{Kind: pull.EventStep, Text: "Connected"})
	sink.Event(pull.Event{Kind: pull.EventWarn, Text: "Kept 1 files"})
	sink.Event(pull.Event{Kind: pull.EventCount, Text: "fetched version records", N: 3})
	sink.Event(pull.Event{Kind: pull.EventFail, Text: "Failed to write Greet"})
	if got := errOut.String(); got != "✗ Failed to write Greet\n" {
		t.Errorf("stderr = %q, want only the failure", got)
	}
	if out.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", out.String())
	}
}

// A counter redraws its line only on a terminal, and the next line starts
// on a fresh one.
func TestStderrSinkCountsOnlyOnATerminal(t *testing.T) {
	setOutput(t, output.VerbosityNormal, output.FormatPlain)
	events := []pull.Event{
		{Kind: pull.EventCount, Text: "fetched version records", N: 1},
		{Kind: pull.EventCount, Text: "fetched version records", N: 5},
		{Kind: pull.EventStep, Text: "Reconstructing history..."},
	}

	ios, _, _, errOut := iostreams.Test()
	sink := newStderrSink(ios)
	for _, ev := range events {
		sink.Event(ev)
	}
	if got := errOut.String(); got != "Reconstructing history...\n" {
		t.Errorf("off a terminal, stderr = %q, want no counter", got)
	}

	ios, _, _, errOut = iostreams.Test()
	ios.SetStderrTTY(true)
	sink = newStderrSink(ios)
	for _, ev := range events {
		sink.Event(ev)
	}
	want := "\r  1 fetched version records\r  5 fetched version records\nReconstructing history...\n"
	if got := errOut.String(); got != want {
		t.Errorf("on a terminal, stderr = %q, want %q", got, want)
	}
}

// The prompter asks on stderr and returns each answer in turn, including a
// last one that ends without a newline.
func TestStdinPrompterReadsSuccessiveLines(t *testing.T) {
	ios, in, out, errOut := iostreams.Test()
	in.WriteString("key\n  secret  \nn")
	p := newStdinPrompter(ios)
	for _, q := range []struct{ prompt, want string }{
		{"API Key: ", "key"},
		{"API Secret: ", "secret"},
		{"Save credentials globally for future use? [Y/n]: ", "n"},
		{"Again: ", ""},
	} {
		got, err := p.Line(q.prompt)
		if err != nil {
			t.Fatalf("Line(%q): %v", q.prompt, err)
		}
		if got != q.want {
			t.Errorf("Line(%q) = %q, want %q", q.prompt, got, q.want)
		}
	}
	if !strings.HasPrefix(errOut.String(), "API Key: API Secret: Save credentials") {
		t.Errorf("stderr = %q, want the prompts", errOut.String())
	}
	if out.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", out.String())
	}
}
