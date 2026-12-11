package self

import (
	"context"
	"io"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/selfupdate"
)

// UpdateOptions holds what update runs with.
type UpdateOptions struct {
	IO     *iostreams.IOStreams
	Runner run.Runner
	// Env is what the update reads from the machine and GitHub; tests
	// replace it.
	Env selfupdate.Env
	// Current is the running weg's version; ReleaseBuild is true when a
	// weg release build stamped it.
	Current      string
	ReleaseBuild bool
	// Chatter is read when the command runs; quiet drops the progress
	// lines.
	Chatter func() cmdutil.Chatter

	Check             bool
	VerifyAttestation bool
	Output            cmdutil.OutputFlags
}

const updateLong = `Replace this weg with the latest release, once the release is proven intact.

weg contacts GitHub only: the GitHub API, with no credentials, to find the
latest release, and that release's downloads. It sends no telemetry.

The archive is always checked against the release's sha256 checksums file
before anything is written. The checksum proves an intact download, not
its origin. When gh, the GitHub CLI, is installed, weg also runs
gh attestation verify to check the release's build provenance, bound to
the release workflow at the exact tag; without gh that check is skipped
and the output says so. --verify-attestation makes it required.

weg refuses (exit 3) a weg built from source, one installed by Nix or a
package manager, and one in a directory it cannot write; each refusal
names the command that updates that install. The old binary is kept until
the new one runs weg version successfully, and is put back otherwise.

Progress goes to standard error; the result goes to standard output.
--json prints one object with current, latest, update_available, updated,
path, checksum (verified or not_checked) and attestation (verified,
skipped or not_checked); --jq filters it.

Examples:
  weg self update --check
  weg self update
  weg self update --verify-attestation
  weg self update --check --jq .update_available`

// NewCmdUpdate returns the update command. runF replaces the run, for
// tests of the flags; nil updates.
func NewCmdUpdate(f *cmdutil.Factory, runF func(*UpdateOptions) error) *cobra.Command {
	opts := &UpdateOptions{
		IO:           f.IOStreams,
		Runner:       f.Runner,
		Env:          selfupdate.DefaultEnv(),
		Current:      f.Version,
		ReleaseBuild: f.ReleaseBuild,
		Chatter:      f.Chatter,
	}
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update weg to the latest release",
		Long:  updateLong,
		Args:  cmdutil.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if runF != nil {
				return runF(opts)
			}
			return runUpdate(cmd.Context(), opts)
		},
	}
	fl := cmd.Flags()
	fl.BoolVar(&opts.Check, "check", false, "Report whether a newer release exists; change nothing")
	fl.BoolVar(&opts.VerifyAttestation, "verify-attestation", false,
		"Require the release's provenance attestation to verify; fails when gh is missing")
	opts.Output.Add(cmd, "result")
	return cmd
}

func runUpdate(ctx context.Context, o *UpdateOptions) error {
	progress := o.IO.ErrOut
	if o.Chatter != nil && o.Chatter().Quiet {
		progress = io.Discard
	}
	res, err := selfupdate.Update(ctx, o.Env, selfupdate.Options{
		Current:            o.Current,
		ReleaseBuild:       o.ReleaseBuild,
		Check:              o.Check,
		RequireAttestation: o.VerifyAttestation,
		Runner:             o.Runner,
		Progress:           progress,
	})
	if err != nil {
		return err
	}
	return o.Output.Write(o.IO, res)
}
