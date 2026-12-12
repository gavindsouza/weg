package cli

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

// leaf returns a command with a parent, as every command a user runs below
// the root has.
func leaf() *cobra.Command {
	parent := &cobra.Command{Use: "weg"}
	c := &cobra.Command{Use: "status"}
	parent.AddCommand(c)
	return c
}

func TestReportExitCodes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"nil", nil, 0},
		{"usage", errs.Usage(errs.CodeUsage, "bad flag"), 2},
		{"cobra unknown command", errors.New(`unknown command "x" for "weg"`), 2},
		{"refused", errs.Refused(errs.CodeNeedsConfirmation, "pass --yes"), 3},
		{"failure", errs.Failure(errs.CodeFailure, "boom", nil), 1},
		{"plain", errors.New("boom"), 1},
		{"interrupted", fmt.Errorf("pull: %w", context.Canceled), 130},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ios, _, _, _ := iostreams.Test()
			if got := report(ios, leaf(), tt.err); got != tt.want {
				t.Errorf("report(%v) = %d, want %d", tt.err, got, tt.want)
			}
		})
	}
}

// The error and its hint go to stderr as text; stdout stays empty.
func TestReportPrintsTextErrorAndHintOnStderr(t *testing.T) {
	t.Parallel()
	ios, _, out, errOut := iostreams.Test()
	err := errs.Refused(errs.CodeNeedsConfirmation, "sync would delete 2 documents").
		WithHint("pass --allow-delete")
	if got := report(ios, leaf(), err); got != errs.ExitRefused {
		t.Errorf("exit = %d, want %d", got, errs.ExitRefused)
	}
	want := "Error: sync would delete 2 documents\nHint: pass --allow-delete\n"
	if got := errOut.String(); got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
	if out.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", out.String())
	}
}

// A command that printed its error as JSON silences it; the root's own
// SilenceErrors, set so cobra prints nothing, hides nothing.
func TestReportHonoursOnlyACommandsSilenceErrors(t *testing.T) {
	t.Parallel()
	err := errs.Usage(errs.CodeUsage, "bad flag")

	ios, _, _, errOut := iostreams.Test()
	c := leaf()
	c.SilenceErrors = true
	if got := report(ios, c, err); got != errs.ExitUsage {
		t.Errorf("exit = %d, want %d", got, errs.ExitUsage)
	}
	if errOut.Len() != 0 {
		t.Errorf("silenced command: stderr = %q, want nothing", errOut.String())
	}

	ios, _, _, errOut = iostreams.Test()
	r := &cobra.Command{Use: "weg", SilenceErrors: true}
	report(ios, r, err)
	if got := errOut.String(); got != "Error: bad flag\n" {
		t.Errorf("root: stderr = %q, want the error", got)
	}
}

func TestExecuteUnknownCommandExitsUsage(t *testing.T) {
	t.Parallel()
	ios, _, out, errOut := iostreams.Test()
	f := &cmdutil.Factory{
		IOStreams: ios,
		Runner:    &run.Fake{},
		Profile:   compat.Lookup,
		Version:   "1.2.3",
		Getenv:    func(string) string { return "" },
	}
	if got := execute(f, []string{"no-such-command"}); got != errs.ExitUsage {
		t.Errorf("exit = %d, want %d; stderr %q", got, errs.ExitUsage, errOut.String())
	}
	if out.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", out.String())
	}
	if errOut.Len() == 0 {
		t.Error("stderr is empty, want the error")
	}
}

func TestNewFactory(t *testing.T) {
	t.Parallel()
	f := NewFactory()
	if f.IOStreams == nil {
		t.Error("IOStreams is nil")
	}
	if f.Runner == nil {
		t.Error("Runner is nil")
	}
	if f.Profile == nil {
		t.Error("Profile is nil")
	}
	if f.Version == "" {
		t.Error("Version is empty")
	}
	if f.Getenv == nil {
		t.Error("Getenv is nil")
	}
	if f.Now == nil || f.Now().IsZero() {
		t.Error("Now is nil or reads a zero time")
	}
	if f.Chatter == nil {
		t.Error("Chatter is nil")
	} else if got := f.Chatter(); got != (cmdutil.Chatter{}) {
		t.Errorf("Chatter() = %+v, want the zero Chatter", got)
	}
}
