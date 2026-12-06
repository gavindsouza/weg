/*
Copyright © 2025 Gavin <me@gavv.in>

The end of a fast-import replay: the branch moves once the whole stream is
in, then the index and working tree follow.
*/

package gitx

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/run"
)

// Finish ends the stream, moves HEAD's branch from start to the replayed
// tip only if it is still at start, and brings the index entry and working
// tree file of every path the replay wrote or removed to the tip, as plain
// git add, git rm and git commit would leave them. Staged changes to other paths are kept.
//
// It returns the paths it may have changed, sorted, or none when it failed
// before changing anything. When the index or working tree cannot follow,
// the branch is moved back to start and the error is returned with the
// paths, so the caller can restore them.
func (f *FastImport) Finish(ctx context.Context) ([]string, error) {
	if f.target != "" {
		return nil, errs.Failure(errs.CodeFailure, "a replay onto "+f.target+" ends with End and Publish, not Finish", nil)
	}
	if f.closed {
		return nil, errs.Failure(errs.CodeFailure, "the fast-import replay has already ended", nil)
	}
	f.closed = true
	if len(f.touched) == 0 && f.commits == 0 {
		return nil, nil
	}
	tip, tracked, err := f.end(ctx)
	if err != nil {
		return nil, errors.Join(err, f.dropRef(ctx))
	}
	if f.commits > 0 {
		if err := f.moveBranch(ctx, tip); err != nil {
			return nil, err
		}
	}
	touched := slices.Sorted(maps.Keys(f.touched))
	if err := f.checkout(ctx, tip, touched, tracked); err != nil {
		if f.commits > 0 {
			err = errors.Join(err, f.moveBack(ctx, tip))
		}
		return touched, err
	}
	return touched, nil
}

// end ends the stream when commits were made and returns the replayed tip
// (start when none were) and the paths under dir in the start index. Removing
// a path follows git rm --ignore-unmatch, which removes only tracked files,
// and every path written is also added.
func (f *FastImport) end(ctx context.Context) (string, map[string]bool, error) {
	tip := f.start
	if f.commits > 0 {
		var err error
		if tip, err = f.done(ctx); err != nil {
			return "", nil, err
		}
	}
	out, err := f.git.Output(ctx, f.dir, "ls-files", "-z")
	if err != nil {
		return "", nil, err
	}
	tracked := map[string]bool{}
	for p := range strings.SplitSeq(string(out), "\x00") {
		if p != "" {
			tracked[p] = true
		}
	}
	return tip, tracked, nil
}

// done sends done, waits for fast-import to exit and returns the commit
// the scratch ref names.
func (f *FastImport) done(ctx context.Context) (string, error) {
	_, _ = f.w.WriteString("done\n")
	err := f.w.Flush()
	closeErr := f.stream.Close()
	f.stream = nil
	if err != nil || closeErr != nil {
		var stderr string
		if exit, ok := errors.AsType[*run.ExitError](closeErr); ok {
			stderr = string(exit.Stderr)
		}
		return "", failure([]string{"fast-import"}, stderr, errors.Join(err, closeErr))
	}
	out, err := f.git.Output(ctx, f.dir, "rev-parse", "--verify", "--quiet", f.ref+"^{commit}")
	return strings.TrimSpace(string(out)), err
}

// moveBranch moves HEAD, through the branch it names, from start to tip,
// failing if it no longer points at start (an unborn branch must still not
// exist), and deletes the scratch ref.
func (f *FastImport) moveBranch(ctx context.Context, tip string) error {
	msg := fmt.Sprintf("weg: replay %d commits", f.commits)
	err := f.git.Run(ctx, f.dir, "update-ref", "-m", msg, "HEAD", tip, f.start)
	dropErr := f.dropRef(ctx)
	if err != nil {
		return errs.Failure(errs.CodeGit,
			"the branch moved during the replay, so it was left where it is and nothing changed",
			errors.Join(err, dropErr))
	}
	// The branch is at tip; a scratch ref left behind changes nothing.
	return nil
}

// moveBack moves HEAD's branch from tip back to start.
func (f *FastImport) moveBack(ctx context.Context, tip string) error {
	if f.start == "" {
		return f.git.Run(ctx, f.dir, "update-ref", "-m", "weg: undo replay", "-d", "HEAD", tip)
	}
	return f.git.Run(ctx, f.dir, "update-ref", "-m", "weg: undo replay", "HEAD", f.start, tip)
}

// dropRef deletes the scratch ref once fast-import has run.
func (f *FastImport) dropRef(ctx context.Context) error {
	if !f.started {
		return nil
	}
	f.started = false
	return f.git.Run(ctx, f.dir, "update-ref", "-d", f.ref)
}

// checkout sets the index entry of each touched path to tip's, then removes
// the files gone at tip that git rm would have removed, then writes the rest
// as export.WriteFile does, so a directory or a file in the way fails as it
// fails under plain git. Writing the files here, not with git
// checkout, applies no smudge filter and never removes an untracked
// directory in the way.
func (f *FastImport) checkout(ctx context.Context, tip string, touched []string, tracked map[string]bool) error {
	args := []string{"reset", "-q"}
	if tip != "" {
		args = append(args, tip)
	}
	if err := f.git.RunPaths(ctx, f.dir, touched, args...); err != nil {
		return err
	}
	for _, p := range touched {
		if _, present := f.cur[p]; !present && (f.written[p] || tracked[p]) {
			if err := f.removeFile(p); err != nil {
				return err
			}
		}
	}
	for _, p := range touched {
		if _, present := f.cur[p]; !present {
			continue
		}
		if err := fsutil.AtomicWrite(filepath.Join(f.dir, filepath.FromSlash(p)), f.final[p], 0o644); err != nil {
			return errs.Failure(errs.CodeFailure, "cannot replay "+p, err)
		}
	}
	return nil
}

// removeFile removes the file at p, then each parent directory it leaves
// empty up to dir, as git rm does with unlink and rmdir: a missing file is
// already removed, a directory at p stays, and the first parent that is not
// an empty directory stops the climb.
func (f *FastImport) removeFile(p string) error {
	path := filepath.Join(f.dir, filepath.FromSlash(p))
	if isDir(path) {
		return nil
	}
	if err := ignoreMissing(fsutil.Remove(path)); err != nil {
		return errs.Failure(errs.CodeFailure, "cannot remove "+p, err)
	}
	// Removing a directory fails once it is not empty, which ends the climb.
	d := filepath.Dir(filepath.FromSlash(p))
	for d != "." && isDir(filepath.Join(f.dir, d)) && fsutil.Remove(filepath.Join(f.dir, d)) == nil {
		d = filepath.Dir(d)
	}
	return nil
}

// isDir reports whether path is a directory, not following a symlink.
func isDir(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}

// ignoreMissing drops a removal's error when nothing was at its path, as
// git rm counts a missing file as removed.
func ignoreMissing(err error) error {
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil
	}
	return err
}
