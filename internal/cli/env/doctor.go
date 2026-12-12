package env

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/result"
	"github.com/gavindsouza/weg/internal/run"
)

// DoctorOptions holds what doctor runs with.
type DoctorOptions struct {
	IO     *iostreams.IOStreams
	Runner run.Runner

	Output result.Options
}

const doctorLong = `Check the bench and say what is wrong.

doctor checks, without changing anything: weg.toml, devbox, the Python
environment against the one Frappe's version needs, that each app is
checked out on its branch, that each site exists, the services and their
recorded process groups, process-compose's version, .weg/state.json and
the size of the backups.

Text prints one line per check, "✓ Name: message" or "✗ Name: message".
--json prints {"checks": [{"name", "ok", "message"}], "issues": n}; --jq
filters it. The report goes to stdout. With any failed check doctor exits 1.

Examples:
  weg doctor
  weg doctor --json
  weg doctor --jq '.checks[] | select(.ok | not) | .name'`

// NewCmdDoctor returns the doctor command. runF replaces the run, for
// tests of the flags.
func NewCmdDoctor(f *cmdutil.Factory, runF func(*DoctorOptions) error) *cobra.Command {
	opts := &DoctorOptions{IO: f.IOStreams, Runner: f.Runner}
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check the bench and report what is wrong",
		Long:  doctorLong,
		Args:  cmdutil.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if runF != nil {
				return runF(opts)
			}
			asJSON := opts.Output.JSON || opts.Output.JQ != ""
			return cmdutil.JSONError(cmd, opts.IO, asJSON, runDoctor(cmd.Context(), opts))
		},
	}
	fl := cmd.Flags()
	fl.BoolVar(&opts.Output.JSON, "json", false, "Print the checks as JSON")
	fl.StringVar(&opts.Output.JQ, "jq", "", "Filter the JSON report with a jq expression (implies --json)")
	return cmd
}

func runDoctor(ctx context.Context, o *DoctorOptions) error {
	res, err := env.Doctor(ctx, o.Runner, ".", nil)
	if err != nil {
		return err
	}
	if err = result.Write(o.IO, res, o.Output); err != nil {
		return err
	}
	if res.Issues > 0 {
		return errs.Failure(errs.CodeFailure, fmt.Sprintf("%d checks failed", res.Issues), nil)
	}
	return nil
}
