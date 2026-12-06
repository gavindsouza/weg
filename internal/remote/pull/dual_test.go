/*
Copyright © 2025 Gavin <me@gavv.in>

Every history scenario's pull must leave the tip pinned for it, and the
helpers that copy a repository and capture everything a replay may change.
*/
package pull

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/history"
	remote "github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/run"
)

// The values that make a scenario's commits the same from run to run.
const (
	fixedGitDate = "2026-10-01T00:00:00+00:00"
	fixedSiteURL = "http://site.test"
)

var fixedClonedAt = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

// pullResult is pull with the whole fetch result given. The tip the pull
// leaves is checked against the pinned one.
func (r *historyRepo) pullResult(until time.Time, result *remote.FetchResult) error {
	r.t.Helper()
	err := r.pullContext(r.t.Context(), until, result)
	checkPinnedTip(r.t, gitRun(r.t, r.root, "rev-parse", "HEAD"))
	return err
}

// requireSameState fails the test on the first part of the exports that
// differs.
func requireSameState(t *testing.T, want, got map[string]string) {
	t.Helper()
	for _, part := range slices.Sorted(maps.Keys(want)) {
		if want[part] != got[part] {
			t.Fatalf("%s differs:\n%s\nwant:\n%s", part, got[part], want[part])
		}
	}
}

// copyTree copies the directory src, .git included, to a new directory.
func copyTree(tb testing.TB, src string) string {
	tb.Helper()
	dst := tb.TempDir()
	var out strings.Builder
	err := run.Exec{}.Run(tb.Context(), run.Cmd{
		Name: "cp", Args: []string{"-a", src + "/.", dst}, Stdout: &out, Stderr: &out,
	})
	if err != nil {
		tb.Fatalf("copy %s: %v\n%s", src, err, out.String())
	}
	return dst
}

// exportState is everything a writer may change in the repository at root:
// the branch HEAD names (or its commit when detached), the branches and the refs under refs/weg, the
// index, git status with untracked and ignored files, and every directory
// and file outside .git with its bytes, executable bit or symlink target.
// The version cache is left out: the fetch writes it before any commit is
// replayed and only a successful run removes it.
func exportState(t *testing.T, root string) map[string]string {
	t.Helper()
	var status []string
	out := gitRun(t, root, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignored")
	for entry := range strings.SplitSeq(out, "\x00") {
		if len(entry) < 3 || !inCache(entry[3:]) {
			status = append(status, entry)
		}
	}
	head, err := os.ReadFile(filepath.Join(root, ".git", "HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	state := map[string]string{
		"HEAD":   string(head),
		"refs":   gitRun(t, root, "for-each-ref", "refs/heads", "refs/weg"),
		"index":  gitRun(t, root, "ls-files", "-s", "-z"),
		"status": strings.Join(status, "\n"),
	}
	var files strings.Builder
	fsys := os.DirFS(root)
	err = fs.WalkDir(fsys, ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil || rel == "." {
			return err
		}
		switch {
		case (rel == ".git" || inCache(rel)) && d.IsDir():
			return fs.SkipDir
		case d.IsDir():
			fmt.Fprintf(&files, "dir  %s\n", rel)
		case d.Type()&fs.ModeSymlink != 0:
			target, err := fs.ReadLink(fsys, rel)
			fmt.Fprintf(&files, "link %s -> %s\n", rel, target)
			return err
		default:
			info, err := d.Info()
			if err != nil {
				return err
			}
			data, err := fs.ReadFile(fsys, rel)
			fmt.Fprintf(&files, "file %s %v %q\n", rel, info.Mode()&0o111 != 0, data)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	state["files"] = files.String()
	return state
}

// inCache reports whether the slash-separated path rel lies in a version
// cache's directory, at the top or in a subdirectory export.
func inCache(rel string) bool {
	tmp := path.Dir(export.VersionCacheDir)
	return rel == tmp || strings.HasPrefix(rel, tmp+"/") ||
		strings.HasSuffix(rel, "/"+tmp) || strings.Contains(rel, "/"+tmp+"/")
}

// A clone replays the whole history from nothing onto an unborn branch
// and reaches the pinned tip.
func TestCloneReplayBothWriters(t *testing.T) {
	fx := newReconstructFixture(t)
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main")
	gitRun(t, dir, "config", "user.name", "weg-sync[bot]")
	gitRun(t, dir, "config", "user.email", "bot@example.com")
	gitRun(t, dir, "config", "commit.gpgsign", "false")
	cfg := remote.NewSiteConfig(fixedSiteURL, "test")
	cfg.Site.ClonedAt = fixedClonedAt
	cfg.Sync.LastSync = fx.until
	if err := cfg.Save(dir); err != nil {
		t.Fatal(err)
	}
	if err := export.WriteStateIgnore(dir); err != nil {
		t.Fatal(err)
	}
	if err := export.CreateModules(filepath.Join(dir, export.ModulesFile)); err != nil {
		t.Fatal(err)
	}
	client := remote.NewClient(fx.repo.site.server.URL, "key", "secret")
	err := newTestEngine(t).reconstructHistory(t.Context(), historyRun{
		dir:         dir,
		siteURL:     fixedSiteURL,
		modulesFile: filepath.Join(dir, export.ModulesFile),
		fetcher:     history.NewFetcher(client, cfg),
		result:      &remote.FetchResult{Entities: fx.current},
		until:       fx.until,
	})
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	checkPinnedTip(t, gitRun(t, dir, "rev-parse", "HEAD"))
}
