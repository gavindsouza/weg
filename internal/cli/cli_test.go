package cli

import (
	"errors"
	"testing"

	legacyerrors "github.com/gavindsouza/weg/internal/errors"
	"github.com/gavindsouza/weg/internal/errs"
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
}
