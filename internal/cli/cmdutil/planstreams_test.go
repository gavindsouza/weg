package cmdutil

import (
	"testing"

	"github.com/gavindsouza/weg/internal/iostreams"
)

func TestPlanStreamsSendsOutToErrOut(t *testing.T) {
	ios, _, out, errOut := iostreams.Test()
	ios.SetStdoutTTY(true)
	ios.SetColorEnabled(true)
	c := PlanStreams(ios)
	if _, err := c.Out.Write([]byte("plan")); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 || errOut.String() != "plan" {
		t.Errorf("out %q, errOut %q: want the plan on errOut", out, errOut)
	}
	if c.ColorEnabled() || c.IsStdoutTTY() {
		t.Error("the copy keeps colour and the terminal from stdout, not stderr")
	}
	if ios.Out != out {
		t.Error("PlanStreams changed the original streams")
	}
}
