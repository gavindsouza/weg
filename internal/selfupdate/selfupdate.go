// Package selfupdate replaces the running weg with the latest GitHub
// release, once that release is proven intact.
//
// Every refusal comes before any network call: a binary built from source,
// one that Nix or a package manager installed, and one whose directory
// cannot be written are left alone with the command that updates them. The
// release is read from the GitHub API with no credentials. Its archive is
// checked against the release's sha256 checksums file, and against its
// build provenance attestation with gh when gh is installed, before
// anything is written next to weg. The new binary replaces the old one with
// an atomic rename, and the old one is kept until the new one answers
// version with the version it was released as; otherwise the old one is
// put back.
package selfupdate

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

// Statuses of the checksum and attestation checks in a Result.
const (
	StatusVerified   = "verified"
	StatusSkipped    = "skipped"
	StatusNotChecked = "not_checked"
)

// requestTimeout bounds every request of one update, the archive included.
const requestTimeout = 10 * time.Minute

// Env is what Update reads from the machine. Tests replace each part.
type Env struct {
	HTTP       *http.Client
	APIBase    string
	Repo       string
	LookPath   func(string) (string, error)
	Executable func() (string, error)
	GOOS       string
	GOARCH     string
}

// DefaultEnv reads the real GitHub API, PATH and the running binary.
func DefaultEnv() Env {
	return Env{
		HTTP:       &http.Client{Timeout: requestTimeout, CheckRedirect: httpsRedirects},
		APIBase:    "https://api.github.com",
		Repo:       "gavindsouza/weg",
		LookPath:   run.LookPath,
		Executable: executable,
		GOOS:       runtime.GOOS,
		GOARCH:     runtime.GOARCH,
	}
}

// executable returns the running binary's path with every symlink
// resolved, so a link in PATH leads to the file that is replaced.
func executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", errs.Failure(errs.CodeFailure, "find the running weg", err)
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return "", errs.Failure(errs.CodeFailure, "resolve "+exe, err)
	}
	return resolved, nil
}

// Options holds what one update runs with.
type Options struct {
	// Current is the running weg's version.
	Current string
	// ReleaseBuild is true when the release build stamped the version.
	ReleaseBuild bool
	// Check only reports whether a newer release exists.
	Check bool
	// RequireAttestation refuses the update when gh is not installed.
	RequireAttestation bool
	// Runner runs gh and the new weg.
	Runner run.Runner
	// Progress receives one line per step; nil discards them.
	Progress io.Writer
}

// Result is what an update did; its JSON form is the --json output.
// Checksum is verified or not_checked; Attestation is verified, skipped
// (gh is not installed) or not_checked.
type Result struct {
	Current         string `json:"current"`
	Latest          string `json:"latest"`
	UpdateAvailable bool   `json:"update_available"`
	Updated         bool   `json:"updated"`
	Path            string `json:"path"`
	Checksum        string `json:"checksum"`
	Attestation     string `json:"attestation"`
}

// RenderText writes one line saying what changed, followed by the checks
// that ran when weg was replaced.
func (r Result) RenderText(w io.Writer, _ bool) error {
	var b strings.Builder
	switch {
	case r.Updated:
		b.WriteString("Updated weg from " + r.Current + " to " + r.Latest + " at " + r.Path + "\n")
		b.WriteString("checksum: " + r.Checksum + "\nattestation: " + r.Attestation + "\n")
	case r.UpdateAvailable:
		b.WriteString("weg " + r.Latest + " is available (this is " + r.Current +
			"); install it with: weg self update\n")
	default:
		b.WriteString("weg " + r.Current + " is up to date; the latest release is " + r.Latest + "\n")
	}
	if _, err := io.WriteString(w, b.String()); err != nil {
		return errs.Failure(errs.CodeFailure, "write the update result", err)
	}
	return nil
}

// Update finds the latest release and, unless opts.Check is set and when
// it is newer than opts.Current, installs it over the running weg. A
// release that is not newer is reported and never installed.
func Update(ctx context.Context, env Env, opts Options) (Result, error) {
	res := Result{Current: opts.Current, Checksum: StatusNotChecked, Attestation: StatusNotChecked}
	if opts.Progress == nil {
		opts.Progress = io.Discard
	}
	if !opts.ReleaseBuild {
		return res, errs.Refused(errs.CodeNotReleaseBuild,
			"weg self update replaces only a release build of weg").
			WithHint("this weg was built from source; update it with: go install github.com/gavindsouza/weg@latest")
	}
	exe, err := env.Executable()
	if err != nil {
		return res, err
	}
	res.Path = exe
	if err = refuseManaged(exe); err != nil {
		return res, err
	}
	if !opts.Check {
		if err = probeWritable(filepath.Dir(exe)); err != nil {
			return res, err
		}
	}
	rel, err := latestRelease(ctx, env, opts.Current)
	if err != nil {
		return res, err
	}
	res.Latest = rel.Version
	newer, err := isNewer(rel.Version, opts.Current)
	if err != nil {
		return res, err
	}
	res.UpdateAvailable = newer
	if !newer || opts.Check {
		return res, nil
	}
	return apply(ctx, env, opts, rel, res)
}

// apply downloads and checks rel, then installs it at res.Path.
func apply(ctx context.Context, env Env, opts Options, rel release, res Result) (Result, error) {
	archive, err := fetchVerified(ctx, env, rel, opts.Current, opts.Progress)
	if err != nil {
		return res, err
	}
	res.Checksum = StatusVerified
	res.Attestation, err = attest(ctx, env, opts, rel, archive)
	if err != nil {
		return res, err
	}
	bin, err := extractWeg(archive)
	if err != nil {
		return res, err
	}
	if err := replace(ctx, opts, res.Path, bin, rel.Version); err != nil {
		return res, err
	}
	res.Updated = true
	return res, nil
}
