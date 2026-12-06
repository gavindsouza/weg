// Package gitx holds the git calls an export makes, run through a
// run.Runner: commands with literal pathspecs, the small queries on HEAD,
// the index and trees, and the writer that records one site change as one
// authored commit.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

// Git runs the git commands an export makes through a run.Runner. Pathspecs
// are literal: entity paths may contain glob characters ("sales_[old].json")
// that must not match other files. Data from a site (authors, messages,
// revisions) is never placed where git would read it as an option.
//
// A zero Git has no Runner and panics on first use; build one with New.
type Git struct{ r run.Runner }

// New returns a Git that starts git through r.
func New(r run.Runner) Git { return Git{r: r} }

// cmd builds a git command in dir with literal pathspecs.
func (Git) cmd(dir string, args ...string) run.Cmd {
	return run.Cmd{
		Name: "git",
		Args: args,
		Dir:  dir,
		Env:  append(os.Environ(), "GIT_LITERAL_PATHSPECS=1"),
	}
}

// Run runs a git command in dir, returning git's combined output in the
// error.
func (g Git) Run(ctx context.Context, dir string, args ...string) error {
	return g.run(ctx, g.cmd(dir, args...))
}

func (g Git) run(ctx context.Context, c run.Cmd) error {
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	if err := g.r.Run(ctx, c); err != nil {
		return failure(c.Args, out.String(), err)
	}
	return nil
}

// Output runs a git command in dir and returns its standard output alone,
// so output that is parsed carries no warnings.
func (g Git) Output(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return g.output(ctx, g.cmd(dir, args...))
}

// outputEnv is Output with env added to the command's environment, where
// a later entry overrides an earlier one of the same name.
func (g Git) outputEnv(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	c := g.cmd(dir, args...)
	c.Env = append(c.Env, env...)
	return g.output(ctx, c)
}

// Input runs a git command in dir with stdin as its standard input and
// returns its standard output.
func (g Git) Input(ctx context.Context, dir string, stdin io.Reader, args ...string) ([]byte, error) {
	c := g.cmd(dir, args...)
	c.Stdin = stdin
	return g.output(ctx, c)
}

func (g Git) output(ctx context.Context, c run.Cmd) ([]byte, error) {
	out, err := g.r.Output(ctx, c)
	if err != nil {
		var stderr string
		if exit, ok := errors.AsType[*run.ExitError](err); ok {
			stderr = string(exit.Stderr)
		}
		return out, failure(c.Args, stderr, err)
	}
	return out, nil
}

// failure reports a failed git command as "git <subcommand> failed",
// followed by git's output when there was any.
func failure(args []string, out string, err error) error {
	msg := "git " + args[0] + " failed"
	if out = strings.TrimSpace(out); out != "" {
		msg += ": " + out
	}
	return errs.Failure(errs.CodeGit, msg, err)
}

// RunPaths runs a git command that takes the given paths (relative to dir)
// as pathspecs, passed on stdin so any number of them fits. It runs from the
// top of the work tree with dir's prefix on each path: in a subdirectory,
// some commands (git rm) add the current directory as a pathspec of their
// own and then refuse --pathspec-from-file.
func (g Git) RunPaths(ctx context.Context, dir string, paths []string, args ...string) error {
	top, prefix, err := g.workTree(ctx, dir)
	if err != nil {
		return err
	}
	c := g.cmd(top, append(args, "--pathspec-from-file=-", "--pathspec-file-nul")...)
	c.Stdin = strings.NewReader(strings.Join(prefixed(prefix, paths), "\x00"))
	return g.run(ctx, c)
}

// workTree returns the top of dir's work tree and dir's place in it, ""
// or ending in "/".
func (g Git) workTree(ctx context.Context, dir string) (string, string, error) {
	out, err := g.r.Output(ctx, g.cmd(dir, "rev-parse", "--show-toplevel", "--show-prefix"))
	if err != nil {
		return "", "", errs.Failure(errs.CodeGit, "git rev-parse failed: could not locate the work tree of "+dir, err)
	}
	// --show-prefix prints an empty line at the top of the work tree.
	lines := strings.SplitN(strings.TrimRight(string(out), "\n"), "\n", 2)
	top, prefix := lines[0], ""
	if len(lines) == 2 {
		prefix = lines[1]
	}
	return top, prefix, nil
}

// prefixed returns paths (relative to dir) relative to the top of the work
// tree, given dir's prefix there.
func prefixed(prefix string, paths []string) []string {
	full := make([]string, len(paths))
	for i, p := range paths {
		full[i] = prefix + filepath.ToSlash(p)
	}
	return full
}

// Head returns the commit HEAD points at, or "" for an unborn branch.
func (g Git) Head(ctx context.Context, dir string) string {
	out, err := g.r.Output(ctx, g.cmd(dir, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// HasStaged reports whether the index has staged changes (limited to paths,
// when given).
func (g Git) HasStaged(ctx context.Context, dir string, paths ...string) (bool, error) {
	args := []string{"diff", "--cached", "--quiet"}
	if len(paths) > 0 {
		args = append(append(args, "--"), paths...)
	}
	err := g.r.Run(ctx, g.cmd(dir, args...))
	if err == nil {
		return false, nil
	}
	if exit, ok := errors.AsType[*run.ExitError](err); ok && exit.Code == 1 {
		return true, nil
	}
	return false, errs.Failure(errs.CodeGit, "git diff failed: could not check staged changes", err)
}

// CommitAuthored commits staged changes (only paths, when given) with an
// optional author and date (any format git accepts; the committer date is
// set to match). Hooks are skipped: these commits record the site's state,
// and a workspace-collapse hook must not rewrite them. The author, date and
// message travel joined to their option, so none of them can be read as one.
func (g Git) CommitAuthored(ctx context.Context, dir, author, date, msg string, paths ...string) error {
	args := []string{"commit", "--quiet", "--no-verify"}
	if author != "" {
		args = append(args, "--author="+author)
	}
	if date != "" {
		args = append(args, "--date="+date)
	}
	args = append(args, "--message="+msg)
	if len(paths) > 0 {
		args = append(append(args, "--only", "--"), paths...)
	}
	c := g.cmd(dir, args...)
	if date != "" {
		c.Env = append(c.Env, "GIT_COMMITTER_DATE="+date)
	}
	return g.run(ctx, c)
}

// Commit commits staged changes (only paths, when given) with hooks, for
// the commits weg makes on the user's behalf rather than the site's.
func (g Git) Commit(ctx context.Context, dir, msg string, paths ...string) error {
	args := []string{"commit", "--message=" + msg}
	if len(paths) > 0 {
		args = append(append(args, "--"), paths...)
	}
	return g.Run(ctx, dir, args...)
}

// checkRev refuses a revision git would read as an option. Revisions come
// before the "--" that ends options in rev-parse, ls-tree, reset, checkout
// and diff, so a leading "-" there is parsed as a flag.
func checkRev(revs ...string) error {
	for _, rev := range revs {
		if rev == "" || strings.HasPrefix(rev, "-") {
			return errs.Failure(errs.CodeUnsafeArgument,
				fmt.Sprintf("refusing git revision %q: it would be read as an option", rev), nil)
		}
	}
	return nil
}

// IsCommit reports whether rev names a commit. A revision git would read
// as an option names none.
func (g Git) IsCommit(ctx context.Context, dir, rev string) bool {
	if checkRev(rev) != nil {
		return false
	}
	return g.r.Run(ctx, g.cmd(dir, "rev-parse", "--verify", "--quiet", rev+"^{commit}")) == nil
}

// ListTree lists every file in rev's tree, NUL-terminated, with only the
// names when nameOnly is set.
func (g Git) ListTree(ctx context.Context, dir, rev string, nameOnly bool) ([]byte, error) {
	if err := checkRev(rev); err != nil {
		return nil, err
	}
	args := []string{"ls-tree", "-r", "-z"}
	if nameOnly {
		args = append(args, "--name-only")
	}
	return g.Output(ctx, dir, append(args, rev)...)
}

// ResetSoft moves HEAD to rev, keeping the index and work tree.
func (g Git) ResetSoft(ctx context.Context, dir, rev string) error {
	if err := checkRev(rev); err != nil {
		return err
	}
	return g.Run(ctx, dir, "reset", "-q", "--soft", rev)
}

// CheckoutPaths restores paths (relative to dir) from rev into the index
// and work tree.
func (g Git) CheckoutPaths(ctx context.Context, dir, rev string, paths []string) error {
	if err := checkRev(rev); err != nil {
		return err
	}
	return g.RunPaths(ctx, dir, paths, "checkout", "-q", rev)
}

// DiffNameOnly lists the files under dir, relative to it and NUL-terminated,
// that differ between revs, limited to the change kinds in filter when it is
// not empty.
func (g Git) DiffNameOnly(ctx context.Context, dir, filter string, revs ...string) ([]byte, error) {
	if err := checkRev(revs...); err != nil {
		return nil, err
	}
	args := []string{"diff", "--name-only", "-z", "--relative"}
	if filter != "" {
		args = append(args, "--diff-filter="+filter)
	}
	args = append(append(args, revs...), "--", ".")
	return g.Output(ctx, dir, args...)
}
