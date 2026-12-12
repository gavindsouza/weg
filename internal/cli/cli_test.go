package cli

import (
	"context"
	"encoding/json"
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

// jsonLeaf returns a leaf with the --json and --jq flags, set to the
// values given; an empty value leaves its flag unset.
func jsonLeaf(t *testing.T, asJSON, jq string) *cobra.Command {
	t.Helper()
	c := leaf()
	c.Flags().Bool("json", false, "")
	c.Flags().String("jq", "", "")
	for name, v := range map[string]string{"json": asJSON, "jq": jq} {
		if v == "" {
			continue
		}
		if err := c.Flags().Set(name, v); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

// Run with --json or --jq, the error is the one JSON shape on stderr,
// without the hint, and stdout stays empty.
func TestReportPrintsTheErrorShapeAsJSON(t *testing.T) {
	t.Parallel()
	err := errs.Refused(errs.CodeNeedsConfirmation, "sync would delete 2 documents").
		WithHint("pass --allow-delete")
	want := "{\n  \"error\": \"sync would delete 2 documents\",\n" +
		"  \"code\": \"needs_confirmation\",\n  \"retryable\": false\n}\n"
	for _, tt := range []struct{ name, json, jq string }{
		{"json", "true", ""},
		{"jq", "", ".code"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ios, _, out, errOut := iostreams.Test()
			if got := report(ios, jsonLeaf(t, tt.json, tt.jq), err); got != errs.ExitRefused {
				t.Errorf("exit = %d, want %d", got, errs.ExitRefused)
			}
			if got := errOut.String(); got != want {
				t.Errorf("stderr = %q, want %q", got, want)
			}
			if out.Len() != 0 {
				t.Errorf("stdout = %q, want nothing", out.String())
			}
		})
	}
}

// cobra's own errors and cancellation keep their codes in the JSON shape.
func TestReportJSONCodes(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		err  error
		code string
		exit int
	}{
		{errors.New(`unknown command "x" for "weg status"`), errs.CodeUsage, errs.ExitUsage},
		{fmt.Errorf("pull: %w", context.Canceled), errs.CodeInterrupted, errs.ExitInterrupted},
		{errors.New("boom"), errs.CodeFailure, errs.ExitFailure},
	} {
		ios, _, _, errOut := iostreams.Test()
		if got := report(ios, jsonLeaf(t, "true", ""), tt.err); got != tt.exit {
			t.Errorf("report(%v) = %d, want %d", tt.err, got, tt.exit)
		}
		var p errs.Payload
		if err := json.Unmarshal(errOut.Bytes(), &p); err != nil || p.Code != tt.code {
			t.Errorf("report(%v): stderr %q (%v), want code %s", tt.err, errOut, err, tt.code)
		}
	}
}

// A command with --json and --jq that was passed neither reports text.
func TestReportTextWithoutJSON(t *testing.T) {
	t.Parallel()
	ios, _, _, errOut := iostreams.Test()
	report(ios, jsonLeaf(t, "", ""), errs.Usage(errs.CodeUsage, "bad flag"))
	if got := errOut.String(); got != "Error: bad flag\n" {
		t.Errorf("stderr = %q, want the text error", got)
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
