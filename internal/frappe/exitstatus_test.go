package frappe

import (
	"errors"
	"syscall"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

func TestExitStatus(t *testing.T) {
	other := errors.New("boom")
	for _, tc := range []struct {
		name     string
		in       error
		wantExit int
		wantCode string
		same     bool
	}{
		{"nil", nil, 0, "", true},
		{"other", other, 1, "", true},
		{"status", &run.ExitError{Name: "py", Code: 3}, 3, errs.CodeExitStatus, false},
		{"interrupt", &run.ExitError{Name: "py", Code: -1, Signal: syscall.SIGINT}, 130, errs.CodeInterrupted, false},
		{"kill", &run.ExitError{Name: "py", Code: -1, Signal: syscall.SIGKILL}, 137, errs.CodeExitStatus, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ExitStatus(tc.in)
			if tc.in == nil {
				if got != nil {
					t.Fatalf("got %v", got)
				}
				return
			}
			if tc.same {
				if !errors.Is(got, tc.in) {
					t.Fatalf("changed %v", got)
				}
				return
			}
			var e *errs.Error
			if !errors.As(got, &e) || e.Exit != tc.wantExit || e.Code != tc.wantCode {
				t.Fatalf("got %#v", got)
			}
		})
	}
}
