package cli

import (
	"errors"

	legacyerrors "github.com/gavindsouza/weg/internal/errors"
	"github.com/gavindsouza/weg/internal/errs"
)

// Main runs weg and returns the process exit code.
func Main() int {
	f := NewFactory()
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
