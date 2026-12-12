package cmdutil

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
)

func TestJSONErrorPrintsThePayload(t *testing.T) {
	ios, _, out, errOut := iostreams.Test()
	cmd := &cobra.Command{}
	in := errs.Refused(errs.CodeNeedsConfirmation, "pass --yes")
	got := JSONError(cmd, ios, true, in)
	if !errors.Is(got, in) || errs.ExitCode(got) != errs.ExitRefused {
		t.Fatalf("JSONError returned %v, want the error unchanged", got)
	}
	if !cmd.SilenceErrors {
		t.Error("cobra would print the error a second time")
	}
	if out.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", out)
	}
	var p errs.Payload
	if err := json.Unmarshal(errOut.Bytes(), &p); err != nil {
		t.Fatalf("stderr %q: %v", errOut, err)
	}
	if p.Code != errs.CodeNeedsConfirmation || p.Error != "pass --yes" || p.Retryable {
		t.Errorf("payload = %+v", p)
	}
}

func TestJSONErrorMapsCancellation(t *testing.T) {
	ios, _, _, errOut := iostreams.Test()
	_ = JSONError(&cobra.Command{}, ios, true, context.Canceled)
	var p errs.Payload
	if err := json.Unmarshal(errOut.Bytes(), &p); err != nil || p.Code != errs.CodeInterrupted {
		t.Errorf("payload %q (%v), want code %s", errOut, err, errs.CodeInterrupted)
	}
}

func TestJSONErrorWithoutJSONOrError(t *testing.T) {
	ios, _, _, errOut := iostreams.Test()
	plain := errors.New("boom")
	for _, tt := range []struct {
		asJSON bool
		err    error
	}{{false, plain}, {true, nil}} {
		cmd := &cobra.Command{}
		if got := JSONError(cmd, ios, tt.asJSON, tt.err); !errors.Is(got, tt.err) {
			t.Errorf("JSONError(%v, %v) = %v", tt.asJSON, tt.err, got)
		}
		if cmd.SilenceErrors {
			t.Errorf("JSONError(%v, %v) silenced cobra", tt.asJSON, tt.err)
		}
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr = %q, want nothing", errOut)
	}
}
