package export

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/remote/gitx"
)

// The export's on-disk layout, relative to the export directory.
const (
	// WegDir holds weg's own state: site.toml, credentials and caches.
	WegDir = ".weg"
	// PushBaselineFile names the commit the last push sent: read once to
	// start the site branch of an export made before it, then removed.
	PushBaselineFile = ".weg/last_push_commit"
	// SiteFile is the export's committed site.toml.
	SiteFile = ".weg/site.toml"
	// StateIgnoreFile keeps weg's local state out of git.
	StateIgnoreFile = ".weg/.gitignore"
	// CacheDir is the staging cache a clone or pull drops when it succeeds.
	CacheDir = ".weg/tmp"
	// VersionCacheDir holds the fetched version history a resumed clone reuses.
	VersionCacheDir = ".weg/tmp/versions"
	// ModulesFile lists the export's modules, one per line.
	ModulesFile = "modules.txt"
)

// Create creates the export directory and any missing parents.
func Create(dir string) error {
	return fsutil.MkdirAll(dir)
}

// ReadPushBaseline returns the commit recorded as the push baseline of the
// export at dir, trimmed, and whether the file could be read.
func ReadPushBaseline(dir string) (string, bool) {
	data, err := os.ReadFile(filepath.Clean(filepath.Join(dir, PushBaselineFile)))
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(data)), true
}

// RemovePushBaseline removes the push baseline file of the export at dir
// once its site branch exists. A missing file is not an error.
func RemovePushBaseline(dir string) error {
	err := fsutil.Remove(filepath.Join(dir, PushBaselineFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// CreateModules writes an empty modules file at path.
func CreateModules(path string) error {
	return fsutil.AtomicWrite(path, nil, 0o644)
}

// WriteModules writes ModulesBytes(modules) to path.
func WriteModules(path string, modules map[string]bool) error {
	return fsutil.AtomicWrite(path, ModulesBytes(modules), 0o644)
}

// ModulesBytes is the content of modules.txt for the module names in
// modules: sorted and one per line, so the same module set always gives
// the same bytes.
func ModulesBytes(modules map[string]bool) []byte {
	names := make([]string, 0, len(modules))
	for m := range modules {
		names = append(names, m)
	}
	sort.Strings(names)
	return []byte(strings.Join(names, "\n") + "\n")
}

// RemoveCache removes the staging cache of the export at dir.
func RemoveCache(dir string) error {
	return fsutil.RemoveAll(filepath.Join(dir, CacheDir))
}

// RemoveLeftover removes the file rel left in the export at dir by a failed
// run. A file already gone is not an error; a path that leaves the export
// is refused.
func RemoveLeftover(dir, rel string) error {
	if !filepath.IsLocal(rel) {
		return fmt.Errorf("refusing export path %q: it resolves outside the export directory", rel)
	}
	err := fsutil.Remove(filepath.Join(dir, rel))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// ResetForResume preserves the .weg version cache and credentials, wiping the
// rest so a resumed clone rebuilds cleanly from the cached (expensive) JSONL.
func ResetForResume(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read %s: %w", dir, err)
	}
	for _, e := range entries {
		if e.Name() == WegDir {
			continue
		}
		if rmErr := fsutil.RemoveAll(filepath.Join(dir, e.Name())); rmErr != nil {
			return rmErr
		}
	}
	wegDir := filepath.Join(dir, WegDir)
	wegEntries, err := os.ReadDir(wegDir)
	if err != nil {
		return fmt.Errorf("read %s: %w", wegDir, err)
	}
	for _, e := range wegEntries {
		if e.Name() == "tmp" || e.Name() == "credentials.toml" {
			continue
		}
		// The rest of .weg is rewritten by the resumed clone, so an entry
		// that cannot be removed is overwritten later instead.
		_ = fsutil.RemoveAll(filepath.Join(wegDir, e.Name()))
	}
	return nil
}

// outsideExport reports whether a path under the export directory is weg's
// own state rather than exported site content.
func outsideExport(p string) bool {
	return strings.HasPrefix(p, WegDir+"/")
}

// ReadCommittedFiles returns the JSON files committed at HEAD under dir, and
// the sibling files of the documents among them (path relative to dir ->
// content), outside .weg/. An unborn HEAD yields an empty map. Reading HEAD
// rather than the working tree keeps uncommitted local edits out of the
// replayed site history.
//
// The export may be a subdirectory of the repository (weg -C catalog), so
// paths are listed relative to dir, the way every other git call here and
// the entity file paths see them.
func ReadCommittedFiles(ctx context.Context, git gitx.Git, dir string) (map[string][]byte, error) {
	if git.Head(ctx, dir) == "" {
		return map[string][]byte{}, nil
	}
	return ReadCommittedFilesAt(ctx, git, dir, "HEAD")
}

// ReadCommittedFilesAt is ReadCommittedFiles for the commit rev, such as
// the site branch's tip; an empty rev yields an empty map.
func ReadCommittedFilesAt(ctx context.Context, git gitx.Git, dir, rev string) (map[string][]byte, error) {
	if rev == "" {
		return map[string][]byte{}, nil
	}
	out, err := git.ListTree(ctx, dir, rev, false)
	if err != nil {
		return nil, errs.Failure(errs.CodeGit, "git ls-tree failed: could not list "+rev, err)
	}
	paths, batch := committedJSON(out)
	if len(paths) == 0 {
		return map[string][]byte{}, nil
	}
	blobs, err := git.Input(ctx, dir, &batch, "cat-file", "--batch")
	if err != nil {
		return nil, errs.Failure(errs.CodeGit, "git cat-file failed: could not read the blobs of "+rev, err)
	}
	return readBlobs(blobs, paths)
}

// ReadCommittedPathsAt returns those of the files rels of the export at dir
// that the commit rev holds (path relative to dir -> content), such as its
// modules.txt and site.toml; an empty rev holds none.
func ReadCommittedPathsAt(
	ctx context.Context, git gitx.Git, dir, rev string, rels ...string,
) (map[string][]byte, error) {
	if rev == "" || len(rels) == 0 {
		return map[string][]byte{}, nil
	}
	var batch bytes.Buffer
	for _, rel := range rels {
		batch.WriteString(rev + ":./" + rel + "\n")
	}
	blobs, err := git.Input(ctx, dir, &batch, "cat-file", "--batch")
	if err != nil {
		return nil, errs.Failure(errs.CodeGit, "git cat-file failed: could not read the files of "+rev, err)
	}
	return readBlobs(blobs, rels)
}

// committedJSON picks the export's JSON blobs and the sibling files of its
// documents out of `git ls-tree -r -z` output: their paths, and a `git
// cat-file --batch` request for them in the same order.
func committedJSON(lsTree []byte) ([]string, bytes.Buffer) {
	var paths []string
	var batch bytes.Buffer
	for _, entry := range bytes.Split(lsTree, []byte{0}) {
		// "<mode> <type> <sha>\t<path>"
		meta, path, ok := strings.Cut(string(entry), "\t")
		if !ok || !strings.Contains(meta, " blob ") || outsideExport(path) {
			continue
		}
		if _, sibling := EntityOfSibling(path); !sibling && !strings.HasSuffix(path, ".json") {
			continue
		}
		fields := strings.Fields(meta)
		paths = append(paths, path)
		batch.WriteString(fields[2] + "\n")
	}
	return paths, batch
}

// readBlobs splits `git cat-file --batch` output into the contents of paths,
// which name the requested blobs in order. A blob reported missing is left
// out.
func readBlobs(blobs []byte, paths []string) (map[string][]byte, error) {
	files := make(map[string][]byte, len(paths))
	r := bufio.NewReader(bytes.NewReader(blobs))
	for _, path := range paths {
		header, err := r.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("git cat-file: truncated output at %s", path)
		}
		if strings.HasSuffix(header, " missing\n") {
			continue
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
