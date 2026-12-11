package export

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"testing"

	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/run"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// An old export's push baseline reads back trimmed, and removing it twice
// is not an error: a missing file is already migrated.
func TestPushBaselineReadAndRemove(t *testing.T) {
	dir := t.TempDir()
	if _, ok := ReadPushBaseline(dir); ok {
		t.Error("ReadPushBaseline found a baseline in an empty export")
	}
	const commit = "0123456789abcdef0123456789abcdef01234567"
	path := filepath.Join(dir, ".weg", "last_push_commit")
	writeFile(t, path, commit+"\n")
	if got, ok := ReadPushBaseline(dir); !ok || got != commit {
		t.Errorf("ReadPushBaseline = %q, %v; want %q", got, ok, commit)
	}
	for range 2 {
		if err := RemovePushBaseline(dir); err != nil {
			t.Fatalf("RemovePushBaseline: %v", err)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("stat after RemovePushBaseline: %v, want the file gone", err)
	}
}

func TestModulesFileBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), ModulesFile)
	if err := CreateModules(path); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "" {
		t.Errorf("CreateModules wrote %q, want an empty file", got)
	}
	if err := WriteModules(path, map[string]bool{"Selling": true, "Accounts": true, "": true}); err != nil {
		t.Fatal(err)
	}
	if got, want := readFile(t, path), "\nAccounts\nSelling\n"; got != want {
		t.Errorf("WriteModules wrote %q, want %q", got, want)
	}
	if err := WriteModules(path, nil); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "\n" {
		t.Errorf("WriteModules(nil) wrote %q, want a single newline", got)
	}
}

func TestWriteEntityBytes(t *testing.T) {
	dir := t.TempDir()
	data := map[string]any{"name": "Calc", "script": "x = 1\n", "idx": 2}
	rel := "projects/server_script/calc.json"
	if err := WriteEntity(dir, site.Entity{FilePath: rel, Data: data}); err != nil {
		t.Fatal(err)
	}
	want, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(dir, rel)); got != string(want) {
		t.Errorf("file = %q, want %q", got, want)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "projects", "server_script"))
	if err != nil || len(entries) != 1 {
		t.Errorf("directory holds %v (%v), want only calc.json", entries, err)
	}
}

func TestResetForResumeKeepsCacheAndCredentials(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{
		".weg/tmp/versions/Server Script.jsonl", ".weg/credentials.toml",
		".weg/site.toml", ".weg/.gitignore", ".git/HEAD", "projects/server_script/a.json", "modules.txt",
	} {
		writeFile(t, filepath.Join(dir, p), "x")
	}
	if err := ResetForResume(dir); err != nil {
		t.Fatal(err)
	}
	var left []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			left = append(left, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(left)
	if want := []string{".weg/credentials.toml", ".weg/tmp/versions/Server Script.jsonl"}; !slices.Equal(left, want) {
		t.Errorf("left %q, want %q", left, want)
	}
}

func TestRemoveLeftover(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "m", "a.json"), "{}")
	if err := RemoveLeftover(dir, "m/a.json"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "m", "a.json")); !os.IsNotExist(err) {
		t.Errorf("file still there: %v", err)
	}
	if err := RemoveLeftover(dir, "m/a.json"); err != nil {
		t.Errorf("removing a missing file = %v, want nil", err)
	}
	if err := RemoveLeftover(dir, "../a.json"); err == nil {
		t.Error("RemoveLeftover accepted a path outside the export")
	}
}

func TestRemoveCache(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, VersionCacheDir, "x.jsonl"), "x")
	writeFile(t, filepath.Join(dir, ".weg", "site.toml"), "x")
	if err := RemoveCache(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, CacheDir)); !os.IsNotExist(err) {
		t.Errorf("cache still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".weg", "site.toml")); err != nil {
		t.Errorf("site.toml removed with the cache: %v", err)
	}
}

// realGit returns a git that runs the real binary, isolated from the
// user's and the system's configuration.
func realGit(t *testing.T) gitx.Git {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Weg Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Weg Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	return gitx.New(run.Exec{})
}

func committedPaths(files map[string][]byte) []string {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths
}

// ReadCommittedFiles reads the export's JSON files at HEAD, skipping weg's
// state and other files, at the repository root and in a subdirectory
// export.
func TestReadCommittedFilesSkipsState(t *testing.T) {
	g, ctx := realGit(t), t.Context()
	for _, sub := range []string{"", "catalog"} {
		t.Run("sub="+sub, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, sub)
			if err := g.Run(ctx, root, "init", "-q"); err != nil {
				t.Fatal(err)
			}
			if files, err := ReadCommittedFiles(ctx, g, dir); err != nil || len(files) != 0 {
				t.Fatalf("unborn HEAD: %v, %v", files, err)
			}
			for p, s := range map[string]string{
				"projects/server_script/a.json": `{"name": "A"}`,
				".weg/cache.json":               "{}",
				"notes.txt":                     "x",
			} {
				writeFile(t, filepath.Join(dir, p), s)
			}
			writeFile(t, filepath.Join(root, "other", "b.json"), "{}")
			if err := g.Run(ctx, root, "add", "-A"); err != nil {
				t.Fatal(err)
			}
			if err := g.Commit(ctx, root, "base"); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(dir, "projects/server_script/a.json"), "local edit")

			files, err := ReadCommittedFiles(ctx, g, dir)
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"projects/server_script/a.json"}
			if sub == "" {
				want = []string{"other/b.json", "projects/server_script/a.json"}
			}
			if got := committedPaths(files); !slices.Equal(got, want) {
				t.Errorf("paths = %q, want %q", got, want)
			}
			if got := string(files["projects/server_script/a.json"]); got != `{"name": "A"}` {
				t.Errorf("content = %q, want the committed one", got)
			}
		})
	}
}

// ReadCommittedPathsAt reads the named files of the export at a commit,
// relative to the export in a subdirectory too, and leaves out one the
// commit does not hold.
func TestReadCommittedPathsAt(t *testing.T) {
	g, ctx := realGit(t), t.Context()
	for _, sub := range []string{"", "catalog"} {
		t.Run("sub="+sub, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, sub)
			if err := g.Run(ctx, root, "init", "-q"); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(dir, ModulesFile), "Custom\nSelling\n")
			writeFile(t, filepath.Join(root, "other", SiteFile), "elsewhere")
			if err := g.Run(ctx, root, "add", "-A"); err != nil {
				t.Fatal(err)
			}
			if err := g.Commit(ctx, root, "base"); err != nil {
				t.Fatal(err)
			}
			rev := g.Head(ctx, root)
			writeFile(t, filepath.Join(dir, ModulesFile), "local edit")

			files, err := ReadCommittedPathsAt(ctx, g, dir, rev, ModulesFile, SiteFile)
			if err != nil {
				t.Fatal(err)
			}
			if got := committedPaths(files); !slices.Equal(got, []string{ModulesFile}) {
				t.Errorf("paths = %q, want only %s", got, ModulesFile)
			}
			if got := string(files[ModulesFile]); got != "Custom\nSelling\n" {
				t.Errorf("content = %q, want the committed one", got)
			}
			if files, err := ReadCommittedPathsAt(ctx, g, dir, "", ModulesFile); err != nil || len(files) != 0 {
				t.Errorf("empty rev: %v, %v; want nothing", files, err)
			}
		})
	}
}

func TestReadBlobsRejectsTruncatedOutput(t *testing.T) {
	if _, err := readBlobs([]byte("abc blob 10\n{}\n"), []string{"a.json"}); err == nil {
		t.Error("readBlobs accepted a short blob")
	}
	if _, err := readBlobs(nil, []string{"a.json"}); err == nil {
		t.Error("readBlobs accepted missing output")
	}
}
