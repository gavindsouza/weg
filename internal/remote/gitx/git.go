// Package gitx holds the git calls an export makes: the command builder with
// literal pathspecs, the small queries on HEAD and the index, and the writer
// that records one site change as one authored commit.
package gitx

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	wegerrors "github.com/gavindsouza/weg/internal/errors"
)

// Command builds a git command in dir. Pathspecs are literal: entity paths
// may contain glob characters ("sales_[old].json") that must not match
// other files.
func Command(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_LITERAL_PATHSPECS=1")
	return cmd
}

// Run runs a git command in dir, returning git's output in the error.
func Run(dir string, args ...string) error {
	if out, err := Command(dir, args...).CombinedOutput(); err != nil {
		return wegerrors.Operation("git "+args[0], strings.TrimSpace(string(out)), err)
	}
	return nil
}

// RunPaths runs a git command that takes the given paths (relative to
// dir) as pathspecs, passed on stdin so any number of them fits. It runs
// from the top of the work tree with dir's prefix on each path: in a
// subdirectory, some commands (git rm) add the current directory as a
// pathspec of their own and then refuse --pathspec-from-file.
func RunPaths(dir string, paths []string, args ...string) error {
	out, err := Command(dir, "rev-parse", "--show-toplevel", "--show-prefix").Output()
	if err != nil {
		return wegerrors.Operation("git rev-parse", "could not locate the work tree of "+dir, err)
	}
	// --show-prefix prints an empty line at the top of the work tree.
	lines := strings.SplitN(strings.TrimRight(string(out), "\n"), "\n", 2)
	top, prefix := lines[0], ""
	if len(lines) == 2 {
		prefix = lines[1]
	}
	full := make([]string, len(paths))
	for i, p := range paths {
		full[i] = prefix + filepath.ToSlash(p)
	}
	args = append(args, "--pathspec-from-file=-", "--pathspec-file-nul")
	cmd := Command(top, args...)
	cmd.Stdin = strings.NewReader(strings.Join(full, "\x00"))
	if out, err := cmd.CombinedOutput(); err != nil {
		return wegerrors.Operation("git "+args[0], strings.TrimSpace(string(out)), err)
	}
	return nil
}

// Head returns the commit HEAD points at, or "" for an unborn branch.
func Head(dir string) string {
	out, err := Command(dir, "rev-parse", "--verify", "--quiet", "HEAD^{commit}").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// HasStaged reports whether the index has staged changes (limited to
// paths, when given).
func HasStaged(dir string, paths ...string) (bool, error) {
	args := []string{"diff", "--cached", "--quiet"}
	if len(paths) > 0 {
		args = append(append(args, "--"), paths...)
	}
	err := Command(dir, args...).Run()
	if err == nil {
		return false, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return true, nil
	}
	return false, wegerrors.Operation("git diff", "could not check staged changes", err)
}

// CommitAuthored commits staged changes (only paths, when given) with an
// optional author and date (any format git accepts; the committer date is set
// to match). Hooks are skipped: these commits record the site's state, and a
// workspace-collapse hook must not rewrite them.
func CommitAuthored(dir, author, date, msg string, paths ...string) error {
	args := []string{"commit", "--quiet", "--no-verify"}
	if author != "" {
		args = append(args, "--author", author)
	}
	if date != "" {
		args = append(args, "--date", date)
	}
	args = append(args, "-m", msg)
	if len(paths) > 0 {
		args = append(append(args, "--only", "--"), paths...)
	}
	cmd := Command(dir, args...)
	if date != "" {
		cmd.Env = append(cmd.Env, "GIT_COMMITTER_DATE="+date)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return wegerrors.Operation("git commit", strings.TrimSpace(string(out)), err)
	}
	return nil
}
