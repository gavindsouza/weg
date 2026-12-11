/*
Copyright © 2025 Gavin <me@gavv.in>
*/

package gitx

import (
	"context"
	"errors"
	"strings"

	"github.com/gavindsouza/weg/internal/run"
)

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

// dropRef deletes the scratch ref once fast-import has run.
func (f *FastImport) dropRef(ctx context.Context) error {
	if !f.started {
		return nil
	}
	f.started = false
	return f.git.Run(ctx, f.dir, "update-ref", "-d", f.ref)
}
