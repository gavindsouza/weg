package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/run"
)

// versionTimeout bounds the new binary's answer to version.
const versionTimeout = 30 * time.Second

// Directories a package manager owns: system binary directories exactly,
// and Homebrew's trees with everything below them.
var (
	systemDirs   = []string{"/usr/bin", "/bin", "/usr/sbin"}
	brewPrefixes = []string{"/usr/local/Cellar/", "/opt/homebrew/", "/home/linuxbrew/"}
)

const nixStorePrefix = "/nix/store/"

// refuseManaged refuses a weg that Nix or a package manager installed, so
// it stays the version that tool recorded.
func refuseManaged(exe string) error {
	if strings.HasPrefix(exe, nixStorePrefix) {
		return errs.Refused(errs.CodeManagedInstall,
			"weg at "+exe+" was installed by Nix; weg self update does not replace it").
			WithHint("installed by Nix: update the flake input or run nix profile upgrade")
	}
	brew := slices.ContainsFunc(brewPrefixes, func(p string) bool { return strings.HasPrefix(exe, p) })
	if brew || slices.Contains(systemDirs, filepath.Dir(exe)) {
		return errs.Refused(errs.CodeManagedInstall,
			"weg at "+exe+" was installed by a package manager; weg self update does not replace it").
			WithHint("installed by a package manager: update it with that package manager")
	}
	return nil
}

// probeWritable proves weg can create a file in dir, where the new binary
// is written before it is renamed into place.
func probeWritable(dir string) error {
	p, err := fsutil.CreateTemp(dir, ".weg-probe-*")
	if err == nil {
		err = fsutil.Remove(p)
	}
	if err != nil {
		return errs.Refused(errs.CodeNotWritable,
			"weg self update cannot write to "+dir+", which holds weg").
			WithHint(fmt.Sprintf("reinstall as a user who can write there with: WEG_INSTALL_DIR=%s sh install.sh, "+
				"or install into ~/.local/bin with: sh install.sh", dir))
	}
	return nil
}

// replace installs bin at exe and keeps the old binary as exe.old until
// the new one answers version with want. Otherwise the old binary is
// renamed back, so exe is never missing and never left broken.
func replace(ctx context.Context, opts Options, exe string, bin []byte, want string) error {
	info, err := os.Stat(exe)
	if err != nil {
		return errs.Failure(errs.CodeFailure, "read the running weg; nothing was replaced", err)
	}
	old, err := os.ReadFile(filepath.Clean(exe))
	if err != nil {
		return errs.Failure(errs.CodeFailure, "read the running weg; nothing was replaced", err)
	}
	newPath, oldPath := exe+".new", exe+".old"
	if err := fsutil.AtomicWrite(newPath, bin, 0o755); err != nil {
		return errs.Failure(errs.CodeFailure, "write the new weg; nothing was replaced", err)
	}
	if err := fsutil.AtomicWrite(oldPath, old, info.Mode().Perm()); err != nil {
		return errs.Failure(errs.CodeFailure, "keep a copy of the running weg; nothing was replaced",
			errors.Join(err, fsutil.Remove(newPath)))
	}
	if err := fsutil.Rename(newPath, exe); err != nil {
		return errs.Failure(errs.CodeFailure, "put the new weg in place; nothing was replaced",
			errors.Join(err, fsutil.Remove(newPath), fsutil.Remove(oldPath)))
	}
	if err := checkInstalled(ctx, opts.Runner, exe, want); err != nil {
		return rollBack(exe, oldPath, err)
	}
	if err := fsutil.Remove(oldPath); err != nil {
		note(opts.Progress, "the old weg is left at %s: %v\n", oldPath, err)
	}
	note(opts.Progress, "Installed weg %s at %s\n", want, exe)
	return nil
}

// rollBack renames the kept binary back over exe after the new one failed
// its check with cause.
func rollBack(exe, oldPath string, cause error) error {
	if err := fsutil.Rename(oldPath, exe); err != nil {
		return errs.Failure(errs.CodeFailure, fmt.Sprintf(
			"the new weg failed its check and the old weg could not be put back; it is kept at %s", oldPath),
			errors.Join(cause, err))
	}
	return errs.Failure(errs.CodeFailure,
		"the new weg failed its check, so the update was rolled back and the old weg is in place", cause)
}

// checkInstalled runs exe version --json and requires its version to be
// want.
func checkInstalled(ctx context.Context, runner run.Runner, exe, want string) error {
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	out, err := runner.Output(ctx, run.Cmd{Name: exe, Args: []string{"version", "--json"}})
	if err != nil {
		return fmt.Errorf("run %s version: %w", exe, err)
	}
	var v struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return fmt.Errorf("read %s version --json: %w", exe, err)
	}
	if strings.TrimPrefix(v.Version, "v") != strings.TrimPrefix(want, "v") {
		return fmt.Errorf("%s reports version %q, not %q", exe, v.Version, want)
	}
	return nil
}
