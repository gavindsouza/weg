/*
Copyright © 2025 Gavin <me@gavv.in>

The branch plumbing a site branch needs: reading and creating refs,
ancestry, the remote copies of a branch, dirty paths and merges.
*/

package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

// argBudget bounds the bytes of pathspecs one command line carries, well
// below the kernel's limit on a single argument list.
const argBudget = 64 << 10

// Ref is a ref and the object it names.
type Ref struct{ Name, OID string }

// RevParse returns the commit rev names, and whether it names one. A
// revision git would read as an option names none.
func (g Git) RevParse(ctx context.Context, dir, rev string) (string, bool) {
	if checkRev(rev) != nil {
		return "", false
	}
	out, err := g.r.Output(ctx, g.cmd(dir, "rev-parse", "--verify", "--quiet", rev+"^{commit}"))
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

// IsAncestor reports whether commit a is an ancestor of commit b, or b
// itself.
func (g Git) IsAncestor(ctx context.Context, dir, a, b string) (bool, error) {
	if err := checkRev(a, b); err != nil {
		return false, err
	}
	err := g.Run(ctx, dir, "merge-base", "--is-ancestor", a, b)
	if err == nil {
		return true, nil
	}
	if exit, ok := errors.AsType[*run.ExitError](err); ok && exit.Code == 1 {
		return false, nil
	}
	return false, err
}

// CheckedOut returns the full ref name of the branch HEAD names, such as
// refs/heads/main, or "" when HEAD is detached.
func (g Git) CheckedOut(ctx context.Context, dir string) (string, error) {
	out, err := g.Output(ctx, dir, "symbolic-ref", "--quiet", "HEAD")
	if err == nil {
		return strings.TrimSpace(string(out)), nil
	}
	if exit, ok := errors.AsType[*run.ExitError](err); ok && exit.Code == 1 {
		return "", nil
	}
	return "", err
}

// RemoteRefs lists the remote-tracking copies of a branch: every
// refs/remotes/<remote>/<suffix>, where suffix is a branch name such as
// weg/site/catalog.
func (g Git) RemoteRefs(ctx context.Context, dir, suffix string) ([]Ref, error) {
	if suffix == "" || strings.HasPrefix(suffix, "/") || strings.ContainsAny(suffix, "*?[\\") {
		return nil, errs.Failure(errs.CodeUnsafeArgument,
			fmt.Sprintf("refusing branch name %q: it must be a plain branch name", suffix), nil)
	}
	out, err := g.Output(ctx, dir, "for-each-ref", "--format=%(refname)%00%(objectname)", "refs/remotes/*/"+suffix)
	if err != nil {
		return nil, err
	}
	var refs []Ref
	for line := range strings.SplitSeq(string(out), "\n") {
		if line == "" {
			continue
		}
		name, oid, ok := strings.Cut(line, "\x00")
		if !ok {
			return nil, errs.Failure(errs.CodeGit, fmt.Sprintf("unexpected git for-each-ref line %q", line), nil)
		}
		refs = append(refs, Ref{Name: name, OID: oid})
	}
	return refs, nil
}

// CheckBranchName refuses name unless git takes it, unchanged, as a branch
// name.
func (g Git) CheckBranchName(ctx context.Context, dir, name string) error {
	refusal := errs.Failure(errs.CodeUnsafeArgument, fmt.Sprintf("%q is not a valid git branch name", name), nil)
	if name == "" || strings.HasPrefix(name, "-") {
		return refusal
	}
	out, err := g.r.Output(ctx, g.cmd(dir, "check-ref-format", "--branch", name))
	if err != nil || strings.TrimSpace(string(out)) != name {
		return refusal
	}
	return nil
}

// CreateRef points the full ref name ref at sha, failing if ref exists.
func (g Git) CreateRef(ctx context.Context, dir, ref, sha string) error {
	if err := errors.Join(checkRef(ref), checkRev(sha)); err != nil {
		return err
	}
	zero, err := g.zeroOID(ctx, dir)
	if err != nil {
		return err
	}
	return g.Run(ctx, dir, "update-ref", "-m", "weg: create "+ref, ref, sha, zero)
}

// DirtyPaths returns which of paths (relative to dir; a directory stands
// for every file below it) have staged, unstaged or untracked changes,
// relative to dir and sorted. Ignored files are not reported.
func (g Git) DirtyPaths(ctx context.Context, dir string, paths []string) ([]string, error) {
	if len(paths) == 0 {
		// git status without a pathspec would report the whole tree.
		return nil, nil
	}
	top, prefix, err := g.workTree(ctx, dir)
	if err != nil {
		return nil, err
	}
	var dirty []string
	for _, chunk := range chunkArgs(prefixed(prefix, paths), argBudget) {
		args := append([]string{"status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames", "--"}, chunk...)
		out, err := g.Output(ctx, top, args...)
		if err == nil {
			dirty, err = appendStatusPaths(dirty, out, prefix)
		}
		if err != nil {
			return nil, err
		}
	}
	slices.Sort(dirty)
	return slices.Compact(dirty), nil
}

// AheadBehind counts the commits only head has (ahead) and the commits only
// base has (behind).
func (g Git) AheadBehind(ctx context.Context, dir, base, head string) (ahead, behind int, err error) {
	if err = checkRev(base, head); err != nil {
		return 0, 0, err
	}
	out, err := g.Output(ctx, dir, "rev-list", "--left-right", "--count", base+"..."+head, "--")
	if err != nil {
		return 0, 0, err
	}
	if _, err = fmt.Sscanf(strings.TrimSpace(string(out)), "%d %d", &behind, &ahead); err != nil {
		return 0, 0, errs.Failure(errs.CodeGit, fmt.Sprintf("unexpected git rev-list count %q", out), err)
	}
	return ahead, behind, nil
}

// StatusEntry is one changed file below dir and its state: untracked,
// conflicted, deleted, added or modified.
type StatusEntry struct {
	Path  string `json:"path"`
	State string `json:"state"`
}

// StatusEntries lists the files below dir with staged, unstaged or
// untracked changes, relative to dir, in git's order. Ignored files are not
// listed.
func (g Git) StatusEntries(ctx context.Context, dir string) ([]StatusEntry, error) {
	top, prefix, err := g.workTree(ctx, dir)
	if err != nil {
		return nil, err
	}
	spec := prefix
	if spec == "" {
		spec = "."
	}
	out, err := g.Output(ctx, top, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames", "--", spec)
	if err != nil {
		return nil, err
	}
	var entries []StatusEntry
	for rec := range strings.SplitSeq(string(out), "\x00") {
		if rec == "" {
			continue
		}
		p, ok := "", len(rec) > 3 && rec[2] == ' '
		if ok {
			p, ok = strings.CutPrefix(rec[3:], prefix)
		}
		if !ok {
			return nil, errs.Failure(errs.CodeGit, fmt.Sprintf("unexpected git status entry %q", rec), nil)
		}
		entries = append(entries, StatusEntry{Path: p, State: statusState(rec[:2])})
	}
	return entries, nil
}

// statusState names the state of a porcelain XY pair.
func statusState(xy string) string {
	switch {
	case xy == "??":
		return "untracked"
	case strings.Contains(xy, "U") || xy == "AA" || xy == "DD":
		return "conflicted"
	case strings.Contains(xy, "D"):
		return "deleted"
	case xy[0] == 'A':
		return "added"
	}
	return "modified"
}

// appendStatusPaths appends the path of each "XY path" entry of git status
// -z output to paths, with prefix (dir's place in the work tree) cut.
func appendStatusPaths(paths []string, out []byte, prefix string) ([]string, error) {
	for rec := range strings.SplitSeq(string(out), "\x00") {
		if rec == "" {
			continue
		}
		p, ok := "", len(rec) > 3 && rec[2] == ' '
		if ok {
			p, ok = strings.CutPrefix(rec[3:], prefix)
		}
		if !ok {
			return nil, errs.Failure(errs.CodeGit, fmt.Sprintf("unexpected git status entry %q", rec), nil)
		}
		paths = append(paths, p)
	}
	return paths, nil
}

// chunkArgs splits args into runs whose bytes stay within budget; an
// argument longer than budget gets a run of its own.
func chunkArgs(args []string, budget int) [][]string {
	var chunks [][]string
	start, size := 0, 0
	for i, a := range args {
		if i > start && size+len(a)+1 > budget {
			chunks = append(chunks, args[start:i])
			start, size = i, 0
		}
		size += len(a) + 1
	}
	return append(chunks, args[start:])
}

// mergeArgs make a merge record what git merge would, without running
// hooks, signing, or stashing the user's changes around it.
var mergeArgs = []string{"merge", "--quiet", "--no-edit", "--no-verify", "--no-gpg-sign", "--no-autostash"}

// Merge merges rev into HEAD's branch: a fast-forward when possible, a
// merge commit otherwise. A conflict stops it as git merge stops, leaving
// the conflict in the index and working tree to resolve or abort.
func (g Git) Merge(ctx context.Context, dir, rev string) error {
	return g.merge(ctx, dir, rev, "--ff")
}

// MergeFastForwardOnly moves HEAD's branch to rev, and the index and
// working tree with it, only as a fast-forward. On an unborn branch it
// checks rev out, refusing any untracked file at one of its paths.
func (g Git) MergeFastForwardOnly(ctx context.Context, dir, rev string) error {
	return g.merge(ctx, dir, rev, "--ff-only")
}

func (g Git) merge(ctx context.Context, dir, rev, ff string) error {
	if err := checkRev(rev); err != nil {
		return err
	}
	err := g.Run(ctx, dir, append(slices.Clone(mergeArgs), ff, rev)...)
	if err == nil {
		return nil
	}
	if _, conflicted := g.RevParse(ctx, dir, "MERGE_HEAD"); conflicted {
		return errs.Failure(errs.CodeGit,
			"merging "+rev+" stopped at conflicts: resolve them and commit, or run git merge --abort", err)
	}
	return err
}

// writeIndexed stores writes, paths relative to dir, in the index and
// checks them out from there, so a merge abort undoes them with the rest.
func (g Git) writeIndexed(ctx context.Context, dir string, writes []FileWrite) error {
	if len(writes) == 0 {
		return nil
	}
	top, prefix, err := g.workTree(ctx, dir)
	if err != nil {
		return err
	}
	paths := make([]string, 0, len(writes))
	for _, w := range writes {
		out, err := g.Input(ctx, dir, bytes.NewReader(w.Data), "hash-object", "-w", "--stdin")
		if err != nil {
			return err
		}
		mode := w.Mode
		if mode == 0 {
			mode = ModeFile
		}
		info := fmt.Sprintf("%o,%s,%s", mode, strings.TrimSpace(string(out)), prefix+filepath.ToSlash(w.Path))
		if err = g.Run(ctx, top, "update-index", "--add", "--cacheinfo", info); err != nil {
			return err
		}
		paths = append(paths, w.Path)
	}
	return g.RunPaths(ctx, dir, paths, "checkout", "-q")
}

// RecordMerge records rev as merged into HEAD's branch while keeping
// HEAD's files, except take, checked out from rev, drop, removed, and
// writes, written with their content: paths relative to dir. It is how a
// push brings what the site now holds of the documents it wrote into the
// user's branch without touching anything else, so a document the push
// did not write keeps its local edit. The merge commit is dated date (any format git accepts; the
// committer date matches), runs no hooks and is never signed. On a
// failure the merge is aborted, leaving HEAD, the index and the work tree
// as they were.
func (g Git) RecordMerge(
	ctx context.Context, dir, rev, date, msg string, take, drop []string, writes []FileWrite,
) error {
	if err := checkRev(rev); err != nil {
		return err
	}
	err := g.recordMerge(ctx, dir, rev, date, msg, take, drop, writes)
	if err == nil {
		return nil
	}
	if _, merging := g.RevParse(ctx, dir, "MERGE_HEAD"); merging {
		if abortErr := g.Run(ctx, dir, "merge", "--abort"); abortErr != nil {
			err = errors.Join(err, abortErr)
		}
	}
	return err
}

func (g Git) recordMerge(
	ctx context.Context, dir, rev, date, msg string, take, drop []string, writes []FileWrite,
) error {
	args := append(slices.Clone(mergeArgs), "--no-ff", "--no-commit", "-s", "ours", rev)
	if err := g.Run(ctx, dir, args...); err != nil {
		return err
	}
	if len(take) > 0 {
		if err := g.RunPaths(ctx, dir, take, "checkout", "-q", rev); err != nil {
			return err
		}
	}
	if len(drop) > 0 {
		if err := g.RunPaths(ctx, dir, drop, "rm", "-q", "--ignore-unmatch"); err != nil {
			return err
		}
	}
	if err := g.writeIndexed(ctx, dir, writes); err != nil {
		return err
	}
	c := g.cmd(dir, "commit", "--quiet", "--no-verify", "--no-gpg-sign", "--date="+date, "--message="+msg)
	c.Env = append(c.Env, "GIT_COMMITTER_DATE="+date)
	return g.run(ctx, c)
}
