package selfupdate

import (
	"context"
	"errors"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/run"
)

// attest checks the archive's build provenance attestation with gh and
// returns the Attestation status. Without gh it is skipped, unless
// opts.RequireAttestation refuses the update instead.
func attest(ctx context.Context, env Env, opts Options, rel release, archive []byte) (string, error) {
	gh, err := env.LookPath("gh")
	if err != nil {
		if opts.RequireAttestation {
			return "", errs.Failure(errs.CodeAttestationFailed,
				"the attestation was required, but gh is not installed to check it; nothing was replaced", nil).
				WithHint("install gh, the GitHub CLI, and run weg self update again")
		}
		note(opts.Progress, "attestation not checked: gh is not installed; "+
			"the checksum proves an intact download, not its origin\n")
		return StatusSkipped, nil
	}
	var bundle []byte
	if u, ok := rel.Assets[bundleName(rel.Version)]; ok {
		bundle, err = get(ctx, env.HTTP, request{url: u, agent: "weg/" + opts.Current, limit: maxBundle})
		if err != nil {
			return "", err
		}
	}
	var temps []string
	defer func() {
		for _, p := range temps {
			_ = fsutil.Remove(p)
		}
	}()
	archivePath, err := writeTemp("weg-update-*.tar.gz", archive)
	if err != nil {
		return "", err
	}
	temps = append(temps, archivePath)
	args := []string{
		"attestation", "verify", archivePath,
		"--repo", env.Repo,
		"--signer-workflow", env.Repo + "/.github/workflows/release.yml",
		"--source-ref", "refs/tags/" + rel.Tag,
		"--deny-self-hosted-runners",
	}
	if bundle != nil {
		bundlePath, err := writeTemp("weg-update-*.sigstore.json", bundle)
		if err != nil {
			return "", err
		}
		temps = append(temps, bundlePath)
		args = append(args, "--bundle", bundlePath)
	}
	if _, err := opts.Runner.Output(ctx, run.Cmd{Name: gh, Args: args}); err != nil {
		return "", attestationFailed(rel, err)
	}
	note(opts.Progress, "attestation verified: built by %s's release workflow from %s\n", env.Repo, rel.Tag)
	return StatusVerified, nil
}

// writeTemp writes data to a new file in the system temporary directory
// and returns its path. The caller removes it.
func writeTemp(pattern string, data []byte) (string, error) {
	p, err := fsutil.CreateTemp("", pattern)
	if err != nil {
		return "", errs.Failure(errs.CodeFailure, "write the release for gh to check", err)
	}
	if err := fsutil.AtomicWrite(p, data, 0o600); err != nil {
		return "", errs.Failure(errs.CodeFailure, "write the release for gh to check",
			errors.Join(err, fsutil.Remove(p)))
	}
	return p, nil
}

// attestationFailed quotes what gh said when it rejected the attestation.
func attestationFailed(rel release, err error) error {
	msg := "gh rejected the attestation of " + rel.Tag + "; nothing was replaced"
	var exit *run.ExitError
	if errors.As(err, &exit) {
		if said := strings.TrimSpace(string(exit.Stderr)); said != "" {
			msg = "gh rejected the attestation of " + rel.Tag + ": " + said + "; nothing was replaced"
		}
	}
	return errs.Failure(errs.CodeAttestationFailed, msg, err).
		WithHint("if gh cannot reach GitHub, check that it is signed in: gh auth status")
}
