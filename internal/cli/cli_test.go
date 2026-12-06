package cli

import (
	"errors"
	"testing"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	legacyerrors "github.com/gavindsouza/weg/internal/errors"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/output"
)

func TestExitCode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"nil", nil, 0},
		{"usage", errs.Usage(errs.CodeUsage, "bad flag"), 2},
		{"refused", errs.Refused(errs.CodeNeedsConfirmation, "pass --yes"), 3},
		{"legacy usage", legacyerrors.Usage("bad flag"), 2},
		{"legacy config", legacyerrors.Config("weg.toml", "read", errors.New("missing")), 3},
		{"plain", errors.New("boom"), 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := exitCode(tt.err); got != tt.want {
				t.Errorf("exitCode(%v) = %d, want %d", tt.err, got, tt.want)
			}
		})
	}
}

func TestNewCmdRootIsTheLegacyRoot(t *testing.T) {
	t.Parallel()
	root := NewCmdRoot(NewFactory())
	if root.Name() != "weg" {
		t.Errorf("root name = %q, want weg", root.Name())
	}
	if root.PersistentPreRunE == nil {
		t.Error("root has no PersistentPreRunE; -C and output setup would not run")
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
	}
}

// Chatter follows the legacy output flags when it is read, not when the
// Factory is built. Not parallel: it sets the legacy output globals.
func TestNewFactoryChatterReadsTheLegacyFlags(t *testing.T) {
	prevLevel, prevFormat := output.Level, output.CurrentFormat
	t.Cleanup(func() { output.Level, output.CurrentFormat = prevLevel, prevFormat })
	f := NewFactory()
	for _, tt := range []struct {
		level  output.Verbosity
		format output.Format
		want   cmdutil.Chatter
	}{
		{output.VerbosityNormal, output.FormatPlain, cmdutil.Chatter{}},
		{output.VerbosityVerbose, output.FormatTable, cmdutil.Chatter{}},
		{output.VerbosityQuiet, output.FormatPlain, cmdutil.Chatter{Quiet: true}},
		{output.VerbosityNormal, output.FormatJSON, cmdutil.Chatter{JSON: true}},
		{output.VerbosityQuiet, output.FormatJSON, cmdutil.Chatter{Quiet: true, JSON: true}},
	} {
		output.Level, output.CurrentFormat = tt.level, tt.format
		if got := f.Chatter(); got != tt.want {
			t.Errorf("Chatter() at level %d, format %q = %+v, want %+v", tt.level, tt.format, got, tt.want)
		}
	}
}
