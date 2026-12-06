package gitx

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/run"
)

// literal makes the reference writer's pathspecs literal, as Git.cmd does.
var literal = []string{"GIT_LITERAL_PATHSPECS=1"}

func gitEnv(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	out, err := realGit(t, dir, "", env, args...)
	if exit, ok := errors.AsType[*run.ExitError](err); ok {
		t.Fatalf("git %v: %v\n%s", args, err, exit.Stderr)
	} else if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

// revOf returns the commit rev names in dir, or "" when it names none.
func revOf(t *testing.T, dir, rev string) string {
	t.Helper()
	out, err := realGit(t, dir, "", nil, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// perCommit records cs in the export at dir as the per-commit writer did:
// git rm, then write and git add each file, then git commit --only the
// commit's paths when any of them is staged.
func perCommit(t *testing.T, dir string, cs []ReplayCommit) {
	t.Helper()
	for _, c := range cs {
		paths := slices.Clone(c.Removed)
		if len(c.Removed) > 0 {
			gitEnv(t, dir, literal, append([]string{"rm", "-q", "-f", "--ignore-unmatch", "--"}, c.Removed...)...)
		}
		for _, w := range c.Writes {
			paths = append(paths, w.Path)
			writeFile(t, filepath.Join(dir, w.Path), string(w.Data))
			gitEnv(t, dir, literal, "add", "--", w.Path)
		}
		if len(paths) == 0 {
			continue
		}
		staged := append([]string{"diff", "--cached", "--quiet", "--"}, paths...)
		if _, err := realGit(t, dir, "", literal, staged...); err == nil {
			continue
		}
		args := []string{"commit", "--quiet", "--no-verify"}
		env := slices.Clone(literal)
		if c.Author != "" {
			args = append(args, "--author="+c.Author)
		}
		if c.Date != "" {
			args = append(args, "--date="+c.Date)
			env = append(env, "GIT_COMMITTER_DATE="+c.Date)
		}
		gitEnv(t, dir, env, append(append(args, "--message="+c.Message, "--only", "--"), paths...)...)
	}
}

// treeFiles lists the work tree at top outside .git: each file with its
// bytes, each directory with a trailing slash.
func treeFiles(t *testing.T, top string) map[string]string {
	t.Helper()
	files := map[string]string{}
	tree := os.DirFS(top)
	err := fs.WalkDir(tree, ".", func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil || path == ".":
			return err
		case path == ".git":
			return fs.SkipDir
		case d.IsDir():
			files[path+"/"] = ""
		default:
			data, err := fs.ReadFile(tree, path)
			files[path] = string(data)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// assertSameRepos compares the branch, index, status and work tree of two
// repositories.
func assertSameRepos(t *testing.T, got, want string) {
	t.Helper()
	if g, w := revOf(t, got, "HEAD"), revOf(t, want, "HEAD"); g != w {
		t.Errorf("HEAD %s, per-commit writer %s\n%s", g, w, gitOut(t, got, "log", "--format=raw", "-3"))
	}
	for _, args := range [][]string{{"ls-files", "-s"}, {"status", "--porcelain"}, {"symbolic-ref", "HEAD"}} {
		if g, w := gitOut(t, got, args...), gitOut(t, want, args...); g != w {
			t.Errorf("git %v:\n%s\nper-commit writer:\n%s", args, g, w)
		}
	}
	if g, w := treeFiles(t, got), treeFiles(t, want); !mapsEqual(g, w) {
		t.Errorf("work tree:\n%q\nper-commit writer:\n%q", g, w)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// bothWriters sets up two repositories with setup, replays cs into sub of
// one with FastImport and Finish and into the other with perCommit, and
// returns the first's top, the second's, the start and Finish's result.
func bothWriters(
	t *testing.T, sub string, setup func(top string), cs []ReplayCommit,
) (top, ref, start string, touched []string, err error) {
	t.Helper()
	top, ref = gitRepo(t), gitRepo(t)
	setup(top)
	setup(ref)
	start = revOf(t, top, "HEAD")
	if other := revOf(t, ref, "HEAD"); other != start {
		t.Fatalf("setup made %s and %s", start, other)
	}
	fi := New(run.Exec{}).FastImport(filepath.Join(top, sub), start)
	for _, c := range cs {
		if _, commitErr := fi.Commit(t.Context(), c); commitErr != nil {
			t.Fatalf("Commit(%s): %v", c.Message, commitErr)
		}
	}
	touched, err = fi.Finish(t.Context())
	perCommit(t, filepath.Join(ref, sub), cs)
	assertNoReplayLeft(t, top)
	return top, ref, start, touched, err
}

func assertTouched(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("touched %q, want %q", got, want)
	}
}

func TestFastImportFinishCreatesBranchOnClone(t *testing.T) {
	fastImportEnv(t)
	cs := []ReplayCommit{
		{
			Author: "Jane Doe <jane@x>", Date: "2026-03-29T01:30:00+01:00", Message: "Add a\n",
			Writes: []FileWrite{write("a b.json", "{}\n"), write("custom/x.json", "x")},
		},
		{Date: "2026-03-29T03:30:00+02:00", Message: "Remove x  ", Removed: []string{"custom/x.json"}},
		{Message: "Make x a directory", Writes: []FileWrite{write("custom/x.json/inner.json", "in")}},
		{Message: "no newline", Removed: []string{"a b.json"}, Writes: []FileWrite{write("ü/naïve.json", "ü")}},
	}
	setup := func(top string) {
		writeFile(t, filepath.Join(top, ".weg", "site.toml"), "url = 'x'\n")
		writeFile(t, filepath.Join(top, ".weg", "last_pull"), "0\n")
	}
	top, ref, _, touched, err := bothWriters(t, "", setup, cs)
	if err != nil {
		t.Fatal(err)
	}
	assertTouched(t, touched, "a b.json", "custom/x.json", "custom/x.json/inner.json", "ü/naïve.json")
	assertSameRepos(t, top, ref)
	if got := treeFiles(t, top)[".weg/site.toml"]; got != "url = 'x'\n" {
		t.Errorf(".weg/site.toml is %q", got)
	}
	if log := gitOut(t, top, "reflog", "-1", "--format=%gs"); log != "weg: replay 4 commits\n" {
		t.Errorf("reflog says %q", log)
	}
}

func TestFastImportFinishInSubdirectoryKeepsOtherStagedChanges(t *testing.T) {
	fastImportEnv(t)
	setup := func(top string) {
		writeFile(t, filepath.Join(top, "catalog", "a.json"), "a")
		writeFile(t, filepath.Join(top, "catalog", "old", "o.json"), "o")
		writeFile(t, filepath.Join(top, "other.txt"), "other")
		gitOut(t, top, "add", ".")
		gitOut(t, top, "commit", "-q", "-m", "root")
		writeFile(t, filepath.Join(top, "catalog", "b.json"), "b")
		gitOut(t, top, "add", ".")
		gitOut(t, top, "commit", "-q", "-m", "second")
		writeFile(t, filepath.Join(top, "other.txt"), "staged")
		writeFile(t, filepath.Join(top, "catalog", "staged.json"), "new")
		gitOut(t, top, "add", "other.txt", "catalog/staged.json")
	}
	cs := []ReplayCommit{
		{
			Date: "2026-10-25T02:30:00+05:45", Message: "Change a",
			Removed: []string{"old/o.json"}, Writes: []FileWrite{write("a.json", "A")},
		},
		{
			Date: "2026-10-25T02:30:00-03:30", Message: "Awkward paths\n\n",
			Writes: []FileWrite{write("-dash.json", "-"), write(`sp ace/q"uote.json`, "q")},
		},
	}
	top, ref, start, touched, err := bothWriters(t, "catalog", setup, cs)
	if err != nil {
		t.Fatal(err)
	}
	assertTouched(t, touched, "-dash.json", "a.json", "old/o.json", `sp ace/q"uote.json`)
	assertSameRepos(t, top, ref)
	if got := revOf(t, top, "HEAD~2"); got != start {
		t.Errorf("HEAD~2 is %s, want the start %s", got, start)
	}
	staged := gitOut(t, top, "diff", "--cached", "--name-only")
	if staged != "catalog/staged.json\nother.txt\n" {
		t.Errorf("staged after Finish:\n%s", staged)
	}
	if _, err := os.Stat(filepath.Join(top, "catalog", "old")); !os.IsNotExist(err) {
		t.Errorf("catalog/old is left after its last file was removed: %v", err)
	}
}

// TestFastImportFinishRemovesWhatGitRmRemoved checks that a removal takes
// a file the replay wrote, a tracked file and a staged new file off the
// disk, and leaves an untracked one.
func TestFastImportFinishRemovesWhatGitRmRemoved(t *testing.T) {
	fastImportEnv(t)
	setup := func(top string) {
		writeFile(t, filepath.Join(top, "tracked.json"), "t")
		gitOut(t, top, "add", ".")
		gitOut(t, top, "commit", "-q", "-m", "root")
		writeFile(t, filepath.Join(top, "untracked.json"), "u")
		writeFile(t, filepath.Join(top, "staged.json"), "s")
		gitOut(t, top, "add", "staged.json")
	}
	cs := []ReplayCommit{
		{Message: "write", Writes: []FileWrite{write("temp.json", "x")}},
		{Message: "remove", Removed: []string{"temp.json", "tracked.json"}},
		{Message: "untracked", Removed: []string{"untracked.json"}},
		{Message: "staged", Removed: []string{"staged.json"}},
	}
	top, ref, _, touched, err := bothWriters(t, "", setup, cs)
	if err != nil {
		t.Fatal(err)
	}
	assertTouched(t, touched, "staged.json", "temp.json", "tracked.json", "untracked.json")
	assertSameRepos(t, top, ref)
	files := treeFiles(t, top)
	onDisk := map[string]bool{"temp.json": false, "tracked.json": false, "staged.json": false, "untracked.json": true}
	for path, want := range onDisk {
		if _, ok := files[path]; ok != want {
			t.Errorf("%s on disk: %v, want %v", path, ok, want)
		}
	}
}

// TestFastImportFinishLeavesADirectoryAtARemovedPath checks that a path the
// replay wrote as a file and later removed is not taken off the disk while
// it is a directory there, whether or not the tip keeps files below it.
func TestFastImportFinishLeavesADirectoryAtARemovedPath(t *testing.T) {
	fastImportEnv(t)
	setup := func(top string) {
		writeFile(t, filepath.Join(top, "d", "f.json"), "f")
		gitOut(t, top, "add", ".")
		gitOut(t, top, "commit", "-q", "-m", "root")
	}
	toFile := ReplayCommit{Message: "file", Removed: []string{"d/f.json"}, Writes: []FileWrite{write("d", "d")}}
	gone := ReplayCommit{Message: "gone", Removed: []string{"d"}}
	back := ReplayCommit{Message: "back", Writes: []FileWrite{write("d/f.json", "F")}}
	for name, cs := range map[string][]ReplayCommit{"back": {toFile, gone, back}, "gone": {toFile, gone}} {
		top, ref, _, touched, err := bothWriters(t, "", setup, cs)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		assertTouched(t, touched, "d", "d/f.json")
		assertSameRepos(t, top, ref)
	}
}

// TestFastImportFinishKeepsAnUntrackedFileAboveARemovedPath checks that
// removing a path below an untracked file, which the per-commit writer
// could not have written, leaves that file alone.
func TestFastImportFinishKeepsAnUntrackedFileAboveARemovedPath(t *testing.T) {
	fastImportEnv(t)
	dir, start := startRepo(t, true)
	writeFile(t, filepath.Join(dir, "notes"), "mine")
	fi := startedFastImport(t, dir, start,
		ReplayCommit{Message: "add", Writes: []FileWrite{write("notes/x.json", "x")}},
		ReplayCommit{Message: "remove", Removed: []string{"notes/x.json"}})
	touched, err := fi.Finish(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	assertTouched(t, touched, "notes/x.json")
	if got := revOf(t, dir, "HEAD~2"); got != start {
		t.Errorf("HEAD~2 is %s, want the start %s", got, start)
	}
	if files := treeFiles(t, dir); !mapsEqual(files, map[string]string{"notes": "mine"}) {
		t.Errorf("work tree after Finish: %q", files)
	}
	assertNoReplayLeft(t, dir)
}

func TestFastImportFinishWithoutCommitsWritesTheReplayedBytes(t *testing.T) {
	fastImportEnv(t)
	setup := func(top string) {
		writeFile(t, filepath.Join(top, "f.json"), "hi")
		writeFile(t, filepath.Join(top, "g.json"), "go")
		gitOut(t, top, "add", ".")
		gitOut(t, top, "commit", "-q", "-m", "root")
		writeFile(t, filepath.Join(top, "f.json"), "unstaged edit")
		writeFile(t, filepath.Join(top, "g.json"), "staged edit")
		gitOut(t, top, "add", "g.json")
	}
	cs := []ReplayCommit{{Message: "same", Writes: []FileWrite{write("f.json", "hi"), write("g.json", "go")}}}
	top, ref, start, touched, err := bothWriters(t, "", setup, cs)
	if err != nil {
		t.Fatal(err)
	}
	assertTouched(t, touched, "f.json", "g.json")
	assertSameRepos(t, top, ref)
	if head := revOf(t, top, "HEAD"); head != start {
		t.Errorf("HEAD moved to %s without a commit", head)
	}
	if status := gitOut(t, top, "status", "--porcelain"); status != "" {
		t.Errorf("status after Finish:\n%s", status)
	}
}

// startRepo returns a repository with one commit when born, or none, and
// the commit.
func startRepo(t *testing.T, born bool) (string, string) {
	t.Helper()
	dir := gitRepo(t)
	if born {
		gitOut(t, dir, "commit", "-q", "--allow-empty", "-m", "root")
	}
	return dir, revOf(t, dir, "HEAD")
}

func startedFastImport(t *testing.T, dir, start string, cs ...ReplayCommit) *FastImport {
	t.Helper()
	fi := New(run.Exec{}).FastImport(dir, start)
	for _, c := range cs {
		if made, err := fi.Commit(t.Context(), c); !made || err != nil {
			t.Fatalf("Commit(%s) = %v, %v", c.Message, made, err)
		}
	}
	return fi
}

func TestFastImportFinishRefusesABranchThatMoved(t *testing.T) {
	fastImportEnv(t)
	for _, born := range []bool{false, true} {
		dir, start := startRepo(t, born)
		fi := startedFastImport(t, dir, start, ReplayCommit{Message: "x", Writes: []FileWrite{write("x.json", "x")}})
		gitOut(t, dir, "commit", "-q", "--allow-empty", "-m", "moved")
		moved := revOf(t, dir, "HEAD")
		touched, err := fi.Finish(t.Context())
		if err == nil || touched != nil {
			t.Fatalf("born=%v: Finish = %q, %v; want an error and nothing touched", born, touched, err)
		}
		if !strings.Contains(err.Error(), "the branch moved during the replay") {
			t.Errorf("born=%v: error %v", born, err)
		}
		if head := revOf(t, dir, "HEAD"); head != moved {
			t.Errorf("born=%v: HEAD is %s, want the commit made meanwhile %s", born, head, moved)
		}
		if files := treeFiles(t, dir); len(files) != 0 {
			t.Errorf("born=%v: work tree changed: %q", born, files)
		}
		if index := gitOut(t, dir, "ls-files", "-s"); index != "" {
			t.Errorf("born=%v: index changed:\n%s", born, index)
		}
		assertNoReplayLeft(t, dir)
	}
}

func TestFastImportFinishMovesTheBranchBackWhenTheIndexIsLocked(t *testing.T) {
	fastImportEnv(t)
	for _, born := range []bool{false, true} {
		dir, start := startRepo(t, born)
		fi := startedFastImport(t, dir, start, ReplayCommit{Message: "x", Writes: []FileWrite{write("x.json", "x")}})
		writeFile(t, filepath.Join(dir, ".git", "index.lock"), "")
		touched, err := fi.Finish(t.Context())
		if err == nil || !strings.Contains(err.Error(), "index.lock") {
			t.Errorf("born=%v: Finish error %v, want the index lock", born, err)
		}
		assertTouched(t, touched, "x.json")
		if head := revOf(t, dir, "HEAD"); head != start {
			t.Errorf("born=%v: HEAD is %q, want the start %q", born, head, start)
		}
		assertNoReplayLeft(t, dir)
	}
}

func TestFastImportFinishStopsAtAnUntrackedDirectory(t *testing.T) {
	fastImportEnv(t)
	dir, start := startRepo(t, true)
	writeFile(t, filepath.Join(dir, "x.json", "keep.txt"), "mine")
	fi := startedFastImport(t, dir, start, ReplayCommit{Message: "x", Writes: []FileWrite{write("x.json", "x")}})
	touched, err := fi.Finish(t.Context())
	if err == nil {
		t.Fatal("Finish wrote a file over an untracked directory")
	}
	assertTouched(t, touched, "x.json")
	if head := revOf(t, dir, "HEAD"); head != start {
		t.Errorf("HEAD is %s, want the start %s", head, start)
	}
	if got := treeFiles(t, dir)["x.json/keep.txt"]; got != "mine" {
		t.Errorf("x.json/keep.txt is %q", got)
	}
	assertNoReplayLeft(t, dir)
}

func TestFastImportFinishEndsTheReplay(t *testing.T) {
	t.Parallel()
	fi := New(&run.Fake{}).FastImport("/export", "")
	if touched, err := fi.Finish(t.Context()); touched != nil || err != nil {
		t.Errorf("Finish without commits = %q, %v", touched, err)
	}
	if _, err := fi.Finish(t.Context()); err == nil {
		t.Error("a second Finish succeeded")
	}
	if _, err := fi.Commit(t.Context(), ReplayCommit{Writes: []FileWrite{write("x.json", "x")}}); err == nil {
		t.Error("Commit after Finish succeeded")
	}
}

// corruptRunner runs real processes and sends a command fast-import does
// not know ahead of everything written to a stream.
type corruptRunner struct{ run.Exec }

func (r corruptRunner) Stream(ctx context.Context, c run.Cmd) (run.Stream, error) {
	s, err := r.Exec.Stream(ctx, c)
	if err != nil {
		return nil, err
	}
	if _, err := io.WriteString(s, "bogus-command\n"); err != nil {
		return nil, errors.Join(err, s.Close())
	}
	return s, nil
}

// A stream fast-import rejects fails Finish with what fast-import printed,
// and the branch stays unborn. fast-import dies on the bad command, so the
// crash report it writes is expected here.
func TestFastImportFinishReportsACorruptedStream(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	fi := New(corruptRunner{}).FastImport(dir, "")
	c := ReplayCommit{Message: "Add a", Writes: []FileWrite{write("a.json", "{}\n")}}
	if _, err := fi.Commit(t.Context(), c); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	touched, err := fi.Finish(t.Context())
	if err == nil || !strings.Contains(err.Error(), "git fast-import failed") ||
		!strings.Contains(err.Error(), "bogus-command") {
		t.Fatalf("Finish = %q, %v; want fast-import's complaint about bogus-command", touched, err)
	}
	t.Logf("Finish: %v", err)
	if touched != nil {
		t.Errorf("Finish touched %q before failing", touched)
	}
	if head := revOf(t, dir, "HEAD"); head != "" {
		t.Errorf("HEAD is born at %s after a failed replay", head)
	}
	if refs := gitOut(t, dir, "for-each-ref", "refs/weg"); refs != "" {
		t.Errorf("refs left under refs/weg:\n%s", refs)
	}
}
