package pull

import (
	"errors"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

// wantCode fails t unless err is an *errs.Error with code and exit status.
func wantCode(t *testing.T, err error, code string, exit int) {
	t.Helper()
	e, ok := errors.AsType[*errs.Error](err)
	if !ok {
		t.Fatalf("err = %v (%T), want an *errs.Error", err, err)
	}
	if e.Code != code || errs.ExitCode(err) != exit {
		t.Errorf("code/exit = %s/%d, want %s/%d (%v)", e.Code, errs.ExitCode(err), code, exit, err)
	}
}

// A pull outside an export is a usage error with a stable code.
func TestPullOutsideAnExportExitsNoProject(t *testing.T) {
	t.Chdir(t.TempDir())
	_, err := Pull(t.Context(), PullOptions{})
	wantCode(t, err, errs.CodeNoProject, errs.ExitUsage)
}

// A clone into a directory that already exists, and holds no partial clone
// to resume, is refused before anything is fetched or written.
func TestCloneRefusesAnExistingExport(t *testing.T) {
	dir := t.TempDir()
	err := Clone(t.Context(), []string{"http://localhost:1/", dir}, CloneOptions{NonInteractive: true})
	wantCode(t, err, errs.CodeExportExists, errs.ExitUsage)
}
