/*
Copyright © 2025 Gavin <me@gavv.in>

Every history scenario runs through both replay writers, each in its own
copy of the same starting repository, and must leave the same export.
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

// pullResult is pull with the whole fetch result given. It runs the pull
// twice: with the other writer on a copy of the repository, then with the
// repository's own writer through pullContext, and fails the test when the
// two leave different exports. The tip the pull leaves is checked against
// the pinned one.
func (r *historyRepo) pullResult(until time.Time, result *remote.FetchResult) error {
	r.t.Helper()
	t := r.t
	start := exportState(t, r.root)

	rel, err := filepath.Rel(r.root, r.dir)
	if err != nil {
		t.Fatal(err)
	}
	shadowRoot := copyTree(t, r.root)
	shadow := &historyRepo{
		t: t, root: shadowRoot, dir: filepath.Join(shadowRoot, rel), site: r.site,
		config: deepCopyConfig(r.config), eng: newTestEngine(t),
	}
	shadow.eng.writer = otherWriter(r.eng.writer)
	shadowErr := shadow.pullContext(t.Context(), until, deepCopyResult(result))

	seen := len(recorded(t, r.eng).events)
	err = r.pullContext(t.Context(), until, result)

	compareWriters(t, start,
		writerRun{kind: r.eng.writer, root: r.root, err: err, events: recorded(t, r.eng).events[seen:]},
		writerRun{kind: shadow.eng.writer, root: shadowRoot, err: shadowErr, events: recorded(t, shadow.eng).events})
	checkPinnedTip(t, gitRun(t, r.root, "rev-parse", "HEAD"))
	return err
}

// otherWriter is the writer that is not k.
func otherWriter(k writerKind) writerKind {
	if k == writerFastImport {
		return writerPerCommit
	}
	return writerFastImport
}

// writerRun is what one writer's run of a scenario left.
type writerRun struct {
	kind   writerKind
	root   string
	err    error
	events []Event
}

// compareWriters fails the test unless both runs succeeded and left the
// same export and reported the same events, or both failed and left the
// same export. The per-commit writer's rollback after a failure is best
// effort (with a stale index.lock it leaves the written file behind), so
// two failures also pass when the fast-import run left the export as it
// started.
func compareWriters(t *testing.T, start map[string]string, a, b writerRun) {
	t.Helper()
	stateA, stateB := exportState(t, a.root), exportState(t, b.root)
	switch {
	case (a.err == nil) != (b.err == nil):
		t.Fatalf("writer %d returned %v, writer %d returned %v", a.kind, a.err, b.kind, b.err)
	case a.err == nil:
		requireSameState(t, stateA, stateB)
		if got, want := eventTexts(a), eventTexts(b); !slices.Equal(got, want) {
			t.Fatalf("events differ:\nwriter %d: %q\nwriter %d: %q", a.kind, got, b.kind, want)
		}
	case maps.Equal(stateA, stateB):
		t.Logf("both writers failed and left the same export")
	default:
		fast := stateA
		if b.kind == writerFastImport {
			fast = stateB
		}
		requireSameState(t, start, fast)
		t.Logf("both writers failed; the fast-import writer left the export as it started")
	}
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

// eventTexts is the kind and text of each event with the run's root
// written as <root>. Running counts are left out: the version fetch runs in
// parallel, so their order and their running totals change from run to run.
func eventTexts(w writerRun) []string {
	var out []string
	for _, ev := range w.events {
		if ev.Kind != EventCount {
			out = append(out, fmt.Sprintf("%d %s", ev.Kind, strings.ReplaceAll(ev.Text, w.root, "<root>")))
		}
	}
	return out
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
// replayed and only a successful run removes it, whichever writer ran.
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

// deepCopyConfig copies c so that a run changing its copy leaves c alone.
// Map and slice fields stay nil when they were.
func deepCopyConfig(c *remote.SiteConfig) *remote.SiteConfig {
	cp := *c
	cp.Site.Apps = maps.Clone(c.Site.Apps)
	cp.Modules = maps.Clone(c.Modules)
	cp.Versions = maps.Clone(c.Versions)
	cp.Sync.Exclude.Patterns = slices.Clone(c.Sync.Exclude.Patterns)
	return &cp
}

// deepCopyResult copies r, documents included, so that a run changing its
// copy leaves r alone. It copies values as they are, so an int in a
// fixture stays an int.
func deepCopyResult(r *remote.FetchResult) *remote.FetchResult {
	cp := *r
	if r.Entities != nil {
		cp.Entities = make([]remote.Entity, len(r.Entities))
		for i, ent := range r.Entities {
			ent.Data = deepCopyDoc(ent.Data)
			cp.Entities[i] = ent
		}
	}
	cp.Modules = maps.Clone(r.Modules)
	cp.Apps = maps.Clone(r.Apps)
	if r.Incomplete != nil {
		cp.Incomplete = make(map[remote.EntityType][]string, len(r.Incomplete))
		for k, v := range r.Incomplete {
			cp.Incomplete[k] = slices.Clone(v)
		}
	}
	cp.ModuleLookupFailed = slices.Clone(r.ModuleLookupFailed)
	return &cp
}

func deepCopyDoc(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = deepCopyValue(v)
	}
	return out
}

func deepCopyValue(v any) any {
	switch v := v.(type) {
	case map[string]any:
		return deepCopyDoc(v)
	case []any:
		if v == nil {
			return v
		}
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = deepCopyValue(x)
		}
		return out
	case []map[string]any:
		if v == nil {
			return v
		}
		out := make([]map[string]any, len(v))
		for i, x := range v {
			out[i] = deepCopyDoc(x)
		}
		return out
	default:
		return v
	}
}

// A clone replays the whole history from nothing onto an unborn branch.
// Both writers, each on its own copy of the new export, leave the same
// export and report the same events.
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
	start := exportState(t, dir)
	shadowDir := copyTree(t, dir)

	clone := func(root string, kind writerKind) writerRun {
		e := newTestEngine(t)
		e.writer = kind
		client := remote.NewClient(fx.repo.site.server.URL, "key", "secret")
		err := e.reconstructHistory(t.Context(), historyRun{
			dir:         root,
			siteURL:     fixedSiteURL,
			modulesFile: filepath.Join(root, export.ModulesFile),
			fetcher:     history.NewFetcher(client, deepCopyConfig(cfg)),
			result:      deepCopyResult(&remote.FetchResult{Entities: fx.current}),
			until:       fx.until,
		})
		return writerRun{kind: kind, root: root, err: err, events: recorded(t, e).events}
	}
	shadow := clone(shadowDir, writerPerCommit)
	primary := clone(dir, writerFastImport)
	if primary.err != nil {
		t.Fatalf("clone: %v", primary.err)
	}
	compareWriters(t, start, primary, shadow)
	checkPinnedTip(t, gitRun(t, dir, "rev-parse", "HEAD"))
}
