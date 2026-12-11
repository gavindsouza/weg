package frappe

import (
	"errors"
	"fmt"
	"syscall"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

// ExitStatus turns the error of a bench process that weg ran in the
// foreground into weg's own. A non-zero exit becomes an error that carries
// the child's status, so weg exits with it; Ctrl-C becomes exit 130 and any
// other signal 128 plus its number. Any other error, and nil, come back
// unchanged.
func ExitStatus(err error) error {
	var ee *run.ExitError
	if !errors.As(err, &ee) {
		return err
	}
	if ee.Signal == syscall.SIGINT {
		return &errs.Error{Code: errs.CodeInterrupted, Message: ee.Name + " was interrupted", Exit: errs.ExitInterrupted}
	}
	if ee.Signal != 0 {
		return &errs.Error{
			Code: errs.CodeExitStatus, Message: fmt.Sprintf("%s was ended by signal %d", ee.Name, int(ee.Signal)),
			Exit: 128 + int(ee.Signal),
		}
	}
	if ee.Code <= 0 {
		return err
	}
	return &errs.Error{
		Code: errs.CodeExitStatus, Message: fmt.Sprintf("%s exited with status %d", ee.Name, ee.Code),
		Exit: ee.Code,
	}
}
