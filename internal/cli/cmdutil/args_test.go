package cmdutil

import (
	"testing"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/errs"
)

func TestArgValidators(t *testing.T) {
	cmd := &cobra.Command{Use: "x"}
	tests := []struct {
		name string
		v    cobra.PositionalArgs
		args []string
		ok   bool
	}{
		{"exact ok", ExactArgs(1), []string{"a"}, true},
		{"exact few", ExactArgs(1), nil, false},
		{"exact many", ExactArgs(1), []string{"a", "b"}, false},
		{"min ok", MinimumArgs(1), []string{"a", "b"}, true},
		{"min few", MinimumArgs(1), nil, false},
		{"range ok", RangeArgs(1, 2), []string{"a", "b"}, true},
		{"range few", RangeArgs(1, 2), nil, false},
		{"range many", RangeArgs(1, 2), []string{"a", "b", "c"}, false},
		{"none ok", NoArgs, nil, true},
		{"none given", NoArgs, []string{"a"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.v(cmd, tt.args)
			if tt.ok {
				if err != nil {
					t.Fatalf("error = %v", err)
				}
				return
			}
			if got := errs.ExitCode(err); got != errs.ExitUsage {
				t.Errorf("exit code = %d, want %d (err %v)", got, errs.ExitUsage, err)
			}
		})
	}
}
