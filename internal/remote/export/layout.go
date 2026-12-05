/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package export

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/remote/gitx"
)

// WorkspaceDir is the export's expanded workspace directory, outside the
// exported site content.
const WorkspaceDir = "weg_workspace"

// ResetForResume preserves the .weg version cache and credentials, wiping the
// rest so a resumed clone rebuilds cleanly from the cached (expensive) JSONL.
func ResetForResume(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() == ".weg" {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	wegEntries, err := os.ReadDir(filepath.Join(dir, ".weg"))
	if err != nil {
		return err
	}
	for _, e := range wegEntries {
		if e.Name() == "tmp" || e.Name() == "credentials.toml" {
			continue
		}
		os.RemoveAll(filepath.Join(dir, ".weg", e.Name()))
	}
	return nil
}

// outsideExport reports whether a path under the export directory is weg's
// own state or the workspace rather than exported site content.
func outsideExport(p string) bool {
	return strings.HasPrefix(p, ".weg/") || strings.HasPrefix(p, WorkspaceDir+"/")
}

// ReadCommittedFiles returns the JSON files committed at HEAD under dir (path
// relative to dir -> content), outside .weg/ and the workspace. An unborn HEAD
// yields an empty map. Reading HEAD rather than the working tree keeps
// uncommitted local edits out of the replayed site history.
//
// The export may be a subdirectory of the repository (weg -C catalog), so
// paths are listed relative to dir, the way every other git call here and
// the entity file paths see them.
func ReadCommittedFiles(ctx context.Context, git gitx.Git, dir string) (map[string][]byte, error) {
	files := make(map[string][]byte)
	if git.Head(ctx, dir) == "" {
		return files, nil
	}
	out, err := git.ListTree(ctx, dir, "HEAD", false)
	if err != nil {
		return nil, errs.Failure(errs.CodeGit, "git ls-tree failed: could not list HEAD", err)
	}

	var paths []string
	var batch bytes.Buffer
	for _, entry := range bytes.Split(out, []byte{0}) {
		// "<mode> <type> <sha>\t<path>"
		meta, path, ok := strings.Cut(string(entry), "\t")
		if !ok || !strings.HasSuffix(path, ".json") || !strings.Contains(meta, " blob ") || outsideExport(path) {
			continue
		}
		fields := strings.Fields(meta)
		paths = append(paths, path)
		batch.WriteString(fields[2] + "\n")
	}
	if len(paths) == 0 {
		return files, nil
	}

	blobs, err := git.Input(ctx, dir, &batch, "cat-file", "--batch")
	if err != nil {
		return nil, errs.Failure(errs.CodeGit, "git cat-file failed: could not read HEAD blobs", err)
	}
	r := bufio.NewReader(bytes.NewReader(blobs))
	for _, path := range paths {
		header, err := r.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("git cat-file: truncated output at %s", path)
		}
		var sha, kind string
		var size int
		if _, err := fmt.Sscanf(header, "%s %s %d", &sha, &kind, &size); err != nil {
			return nil, fmt.Errorf("git cat-file: unexpected header %q", strings.TrimSpace(header))
		}
		content := make([]byte, size)
		if _, err := io.ReadFull(r, content); err != nil {
			return nil, fmt.Errorf("git cat-file: short read for %s: %w", path, err)
		}
		if _, err := r.ReadByte(); err != nil { // trailing newline
			return nil, fmt.Errorf("git cat-file: truncated output at %s", path)
		}
		files[path] = content
	}
	return files, nil
}
