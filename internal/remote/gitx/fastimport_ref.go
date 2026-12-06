/*
Copyright © 2025 Gavin <me@gavv.in>

A fast-import replay onto a named ref, such as an export's site branch:
the ref moves by compare-and-swap and HEAD, the index and the working tree
are never touched.
*/

package gitx

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
)

// FastImportRef records replayed commits for the export at dir onto ref, a
// full ref name such as refs/heads/weg/site/catalog. The first commit's
// parent, and the tree the replay starts from, is parent ("" for a root
// commit). refExists says whether ref must still be at parent when the
// replay is published, or must still not exist. Paths are relative to dir,
// and the rest of the tree is carried from parent, as with FastImport.
//
// A replay in ref mode ends with End, then Publish or Discard.
func (g Git) FastImportRef(dir, ref, parent string, refExists bool) *FastImport {
	f := g.FastImport(dir, parent)
	f.target, f.refExists = ref, refExists
	return f
}

// Made returns the number of commits the replay has made.
func (f *FastImport) Made() int { return f.commits }

// End ends the stream and returns the replayed tip: the scratch ref's
// commit, or the parent when no commit was made. The scratch ref is kept
// until Publish or Discard.
func (f *FastImport) End(ctx context.Context) (string, error) {
	if f.target == "" {
		return "", errs.Failure(errs.CodeFailure, "End ends a replay onto a named ref; this replay ends with Finish", nil)
	}
	if f.closed {
		return "", errs.Failure(errs.CodeFailure, "the fast-import replay has already ended", nil)
	}
	f.closed = true
	tip := f.start
	if f.stream != nil {
		var err error
		if tip, err = f.done(ctx); err != nil {
			return "", errors.Join(err, f.dropRef(ctx))
		}
	}
	f.tip, f.ended = tip, true
	return tip, nil
}

// Publish moves the ref to the replayed tip only if it is still where the
// replay expected it (at the parent, or absent), then deletes the scratch
// ref. It never touches HEAD, the index or the working tree.
func (f *FastImport) Publish(ctx context.Context) error {
	if !f.ended {
		return errs.Failure(errs.CodeFailure, "Publish needs a replay that has ended and was not published or discarded", nil)
	}
	f.ended = false
	if f.tip == "" {
		// No commit was made on an empty parent: there is nothing to point at.
		return nil
	}
	old := f.start
	err := checkRef(f.target)
	if err == nil && !f.refExists {
		old, err = f.git.zeroOID(ctx, f.dir)
	}
	if err != nil {
		return errors.Join(err, f.dropRef(ctx))
	}
	msg := fmt.Sprintf("weg: replay %d commits", f.commits)
	err = f.git.Run(ctx, f.dir, "update-ref", "-m", msg, f.target, f.tip, old)
	dropErr := f.dropRef(ctx)
	if err != nil {
		return errs.Failure(errs.CodeGit, "the site branch moved during the pull, so nothing was changed",
			errors.Join(err, dropErr))
	}
	// The ref is at tip; a scratch ref left behind changes nothing.
	return nil
}

// Discard ends the replay without publishing it and deletes the scratch
// ref. It is Abort under the name that pairs with Publish.
func (f *FastImport) Discard(ctx context.Context) error { return f.Abort(ctx) }

// checkRef refuses a ref name that is not a full ref under refs/.
func checkRef(ref string) error {
	if !strings.HasPrefix(ref, "refs/") {
		return errs.Failure(errs.CodeUnsafeArgument,
			fmt.Sprintf("refusing ref %q: it must be a full ref under refs/", ref), nil)
	}
	return nil
}

// zeroOID returns the all-zero object ID of the repository's object
// format, which update-ref reads as "must not exist".
func (g Git) zeroOID(ctx context.Context, dir string) (string, error) {
	out, err := g.Output(ctx, dir, "rev-parse", "--show-object-format")
	if err != nil {
		return "", err
	}
	switch format := strings.TrimSpace(string(out)); format {
	case "sha1":
		return strings.Repeat("0", 40), nil
	case "sha256":
		return strings.Repeat("0", 64), nil
	default:
		return "", errs.Failure(errs.CodeGit, fmt.Sprintf("unknown git object format %q", format), nil)
	}
}
