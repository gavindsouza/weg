package cli

import (
	"errors"
	"os"

	legacyerrors "github.com/gavindsouza/weg/internal/errors"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/toolchain"
)

// Main runs weg and returns the process exit code.
func Main() int {
	f := NewFactory()
	// A failure only means weg's tool directory is not on PATH; the
	// tools it finds elsewhere still work and doctor reports the rest.
	_ = toolchain.PrependPath(os.Getenv, os.Setenv)
	return exitCode(NewCmdRoot(f).Execute())
}

// exitCode maps an error to the exit status. Errors from new commands carry
// their own code; every other error keeps the legacy mapping, so legacy
// commands exit exactly as before.
func exitCode(err error) int {
	if err == nil {
		return errs.ExitOK
	}
	var e *errs.Error
	if errors.As(err, &e) {
		return errs.ExitCode(err)
	}
	return legacyerrors.ExitCode(err)
}
