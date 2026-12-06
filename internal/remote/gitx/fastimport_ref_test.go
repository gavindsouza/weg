package gitx

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

const siteRef = "refs/heads/weg/site/catalog"

// repoState is everything a replay onto a named ref must leave alone: the
// branch HEAD names and its commit, the index file's bytes and entries,
// the status and the work tree's files.
type repoState struct {
	branch, head, indexFile, index, status, files string
}

// stateOf reads the repoState of the repository at dir. Status runs
// without optional locks, so reading it never rewrites the index.
func stateOf(t *testing.T, dir string) repoState {
	t.Helper()
	index, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	noLocks := []string{"GIT_OPTIONAL_LOCKS=0"}
	return repoState{
		branch:    gitOut(t, dir, "symbolic-ref", "HEAD"),
		head:      revOf(t, dir, "HEAD"),
		indexFile: string(index),
		index:     gitEnv(t, dir, noLocks, "ls-files", "-s"),
		status:    gitEnv(t, dir, noLocks, "status", "--porcelain=v1", "--untracked-files=all"),
		files:     fmt.Sprint(treeFiles(t, dir)),
	}
}

func assertState(t *testing.T, dir string, want repoState) {
	t.Helper()
	if got := stateOf(t, dir); got != want {
		t.Errorf("repository changed:\n got %+v\nwant %+v", got, want)
	}
}

// dirtyRepo returns a repository with one commit and a staged change, an
// unstaged change and an untracked file, and the commit.
func dirtyRepo(t *testing.T) (string, string) {
	t.Helper()
	dir := gitRepo(t)
	for _, p := range []string{"staged.json", "unstaged.json", "custom/kept.json"} {
		writeFile(t, filepath.Join(dir, p), "{}\n")
	}
	gitOut(t, dir, "add", ".")
	gitOut(t, dir, "commit", "-q", "-m", "base")
	writeFile(t, filepath.Join(dir, "staged.json"), "{\"staged\": 1}\n")
	gitOut(t, dir, "add", "staged.json")
	writeFile(t, filepath.Join(dir, "unstaged.json"), "{\"unstaged\": 1}\n")
	writeFile(t, filepath.Join(dir, "untracked.json"), "{}\n")
	return dir, revOf(t, dir, "HEAD")
}

// refReplay replays cs onto ref in ref mode and ends the stream.
func refReplay(t *testing.T, dir, parent string, exists bool, cs ...ReplayCommit) (*FastImport, string) {
	t.Helper()
	fi := New(run.Exec{}).FastImportRef(dir, siteRef, parent, exists)
	for _, c := range cs {
		if made, err := fi.Commit(t.Context(), c); !made || err != nil {
			t.Fatalf("Commit(%s) = %v, %v", c.Message, made, err)
		}
	}
	tip, err := fi.End(t.Context())
	if err != nil {
		t.Fatalf("End: %v", err)
	}
	return fi, tip
}

func assertMovedError(t *testing.T, err error) {
	t.Helper()
	e, ok := errors.AsType[*errs.Error](err)
	if !ok || e.Code != errs.CodeGit || !strings.Contains(e.Message, "the site branch moved during the pull") {
		t.Errorf("Publish error %v, want a git failure saying the site branch moved", err)
	}
}

func TestFastImportRefPublishLeavesHeadIndexAndTreeAlone(t *testing.T) {
	fastImportEnv(t)
	dir, base := dirtyRepo(t)
	gitOut(t, dir, "update-ref", siteRef, base)
	before := stateOf(t, dir)

	fi, tip := refReplay(t, dir, base, true,
		ReplayCommit{Message: "Edit kept", Writes: []FileWrite{write("custom/kept.json", "{\"site\": 1}\n")}},
		ReplayCommit{Message: "Add new", Writes: []FileWrite{write("custom/new.json", "{}\n")}},
	)
	if fi.Made() != 2 {
		t.Errorf("Made() = %d, want 2", fi.Made())
	}
	if scratch := gitOut(t, dir, "for-each-ref", "--format=%(objectname)", "refs/weg"); strings.TrimSpace(scratch) != tip {
		t.Errorf("scratch ref after End is %q, want the tip %s", scratch, tip)
	}
	if err := fi.Publish(t.Context()); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	if got := revOf(t, dir, siteRef); got != tip {
		t.Errorf("%s is at %s, want the tip %s", siteRef, got, tip)
	}
	if got := revOf(t, dir, tip+"~2"); got != base {
		t.Errorf("the replay's first parent is %s, want %s", got, base)
	}
	if got := gitOut(t, dir, "show", tip+":custom/kept.json"); got != "{\"site\": 1}\n" {
		t.Errorf("custom/kept.json at the tip is %q", got)
	}
	if got := gitOut(t, dir, "show", tip+":staged.json"); got != "{}\n" {
		t.Errorf("staged.json at the tip is %q, want the parent's: the index is not the replay's start", got)
	}
	if got := gitOut(t, dir, "reflog", "-1", "--format=%gs", siteRef); got != "weg: replay 2 commits\n" {
		t.Errorf("reflog message %q", got)
	}
	assertState(t, dir, before)
	assertNoReplayLeft(t, dir)
	if err := fi.Publish(t.Context()); err == nil {
		t.Error("a second Publish succeeded")
	}
}

func TestFastImportRefPublishRefusesARefCreatedMeanwhile(t *testing.T) {
	fastImportEnv(t)
	for _, born := range []bool{false, true} {
		dir, parent := startRepo(t, born)
		before := stateOf(t, dir)
		fi, _ := refReplay(t, dir, parent, false, ReplayCommit{Message: "x", Writes: []FileWrite{write("x.json", "x")}})
		other := strings.TrimSpace(gitOut(t, dir, "commit-tree", "-m", "someone else",
			strings.TrimSpace(gitOut(t, dir, "mktree"))))
		gitOut(t, dir, "update-ref", siteRef, other)

		assertMovedError(t, fi.Publish(t.Context()))
		if got := revOf(t, dir, siteRef); got != other {
			t.Errorf("born=%v: %s is at %s, want the commit made meanwhile %s", born, siteRef, got, other)
		}
		assertState(t, dir, before)
		assertNoReplayLeft(t, dir)
	}
}

func TestFastImportRefPublishRefusesARefThatMoved(t *testing.T) {
	fastImportEnv(t)
	dir, base := startRepo(t, true)
	gitOut(t, dir, "update-ref", siteRef, base)
	before := stateOf(t, dir)
	fi, _ := refReplay(t, dir, base, true, ReplayCommit{Message: "x", Writes: []FileWrite{write("x.json", "x")}})
	moved := strings.TrimSpace(gitOut(t, dir, "commit-tree", "-p", base, "-m", "moved", base+"^{tree}"))
	gitOut(t, dir, "update-ref", siteRef, moved)

	assertMovedError(t, fi.Publish(t.Context()))
	if got := revOf(t, dir, siteRef); got != moved {
		t.Errorf("%s is at %s, want the commit made meanwhile %s", siteRef, got, moved)
	}
	assertState(t, dir, before)
	assertNoReplayLeft(t, dir)
}

func TestFastImportRefDiscardLeavesTheRef(t *testing.T) {
	fastImportEnv(t)
	dir, base := dirtyRepo(t)
	gitOut(t, dir, "update-ref", siteRef, base)
	before := stateOf(t, dir)
	fi, tip := refReplay(t, dir, base, true, ReplayCommit{Message: "x", Writes: []FileWrite{write("x.json", "x")}})
	if tip == base {
		t.Fatal("End made no commit")
	}
	for range 2 {
		if err := fi.Discard(t.Context()); err != nil {
			t.Fatalf("Discard: %v", err)
		}
	}
	if got := revOf(t, dir, siteRef); got != base {
		t.Errorf("%s is at %s after Discard, want %s", siteRef, got, base)
	}
	assertState(t, dir, before)
	assertNoReplayLeft(t, dir)
	if err := fi.Publish(t.Context()); err == nil {
		t.Error("Publish after Discard succeeded")
	}
}

func TestFastImportRefWithoutCommitsEndsAtTheParent(t *testing.T) {
	fastImportEnv(t)
	dir, base := startRepo(t, true)
	gitOut(t, dir, "update-ref", siteRef, base)
	fi := New(run.Exec{}).FastImportRef(dir, siteRef, base, true)
	tip, err := fi.End(t.Context())
	if err != nil || tip != base || fi.Made() != 0 {
		t.Fatalf("End = %s, %v with %d made; want the parent %s and none made", tip, err, fi.Made(), base)
	}
	if err := fi.Publish(t.Context()); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if got := revOf(t, dir, siteRef); got != base {
		t.Errorf("%s is at %s, want %s", siteRef, got, base)
	}
	assertNoReplayLeft(t, dir)
}

func TestFastImportRefModesKeepTheirOwnEnds(t *testing.T) {
	fastImportEnv(t)
	dir, base := startRepo(t, true)
	if _, err := New(run.Exec{}).FastImportRef(dir, siteRef, base, false).Finish(t.Context()); err == nil {
		t.Error("Finish on a replay onto a named ref succeeded")
	}
	if _, err := New(run.Exec{}).FastImport(dir, base).End(t.Context()); err == nil {
		t.Error("End on a replay onto HEAD succeeded")
	}
	fi := New(run.Exec{}).FastImportRef(dir, "weg/site/catalog", base, false)
	if _, err := fi.End(t.Context()); err != nil {
		t.Fatal(err)
	}
	if e, ok := errors.AsType[*errs.Error](fi.Publish(t.Context())); !ok || e.Code != errs.CodeUnsafeArgument {
		t.Errorf("Publish to a short ref name: %v, want %s", e, errs.CodeUnsafeArgument)
	}
}

func TestFastImportRefInSubdirectoryCarriesTheRestOfTheTree(t *testing.T) {
	fastImportEnv(t)
	top := gitRepo(t)
	writeFile(t, filepath.Join(top, "README.md"), "top\n")
	writeFile(t, filepath.Join(top, "exports", "catalog", "custom", "a.json"), "{}\n")
	writeFile(t, filepath.Join(top, "exports", "other", "b.json"), "{}\n")
	gitOut(t, top, "add", ".")
	gitOut(t, top, "commit", "-q", "-m", "base")
	base := revOf(t, top, "HEAD")
	dir := filepath.Join(top, "exports", "catalog")
	before := stateOf(t, top)

	fi, tip := refReplay(t, dir, base, false, ReplayCommit{
		Message: "Edit a", Removed: []string{"custom/a.json"},
		Writes: []FileWrite{write("custom/c.json", "{}\n")},
	})
	if err := fi.Publish(t.Context()); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	want := "README.md\nexports/catalog/custom/c.json\nexports/other/b.json\n"
	if got := gitOut(t, top, "ls-tree", "-r", "--name-only", tip); got != want {
		t.Errorf("tree at the tip:\n%s\nwant:\n%s", got, want)
	}
	got, want := gitOut(t, top, "rev-parse", tip+":README.md"), gitOut(t, top, "rev-parse", base+":README.md")
	if got != want {
		t.Errorf("README.md blob %s, want the parent's %s", got, want)
	}
	if got := revOf(t, top, siteRef); got != tip {
		t.Errorf("%s is at %s, want %s", siteRef, got, tip)
	}
	assertState(t, top, before)
	assertNoReplayLeft(t, top)
}

// A commit's State writes land under .weg in the replayed tree, below the
// export's own directory in a subdirectory export; a State path outside
// .weg, and a Writes path inside it, are refused before fast-import starts.
func TestFastImportStateWritesOnlyUnderWeg(t *testing.T) {
	fastImportEnv(t)
	top := gitRepo(t)
	dir := filepath.Join(top, "catalog")
	writeFile(t, filepath.Join(dir, "a.json"), "{}\n")
	gitOut(t, top, "add", ".")
	gitOut(t, top, "commit", "-q", "-m", "base")
	base := revOf(t, top, "HEAD")
	_, tip := refReplay(t, dir, base, false, ReplayCommit{
		Message: "state",
		Writes:  []FileWrite{write("a.json", "{\"a\": 1}\n")},
		State:   []FileWrite{write(".weg/site.toml", "url = 'x'\n"), write(".weg/.gitignore", "tmp/\n")},
	})
	for p, want := range map[string]string{
		"catalog/a.json": "{\"a\": 1}\n", "catalog/.weg/site.toml": "url = 'x'\n", "catalog/.weg/.gitignore": "tmp/\n",
	} {
		if got := gitOut(t, top, "show", tip+":"+p); got != want {
			t.Errorf("%s at the tip is %q, want %q", p, got, want)
		}
	}

	f := startFake()
	fi := New(f).FastImportRef("/export", siteRef, testStart, true)
	for _, c := range []ReplayCommit{
		{Message: "state outside .weg", State: []FileWrite{write("x.json", "x")}},
		{Message: "state is .weg itself", State: []FileWrite{write(".weg", "x")}},
		{Message: "state climbs out", State: []FileWrite{write(".weg/../x.json", "x")}},
		{Message: "state in .git", State: []FileWrite{write(".git/config", "x")}},
		{Message: "state mode", State: []FileWrite{{Path: ".weg/x", Mode: 0o100755, Data: []byte("x")}}},
		{Message: "write into .weg", Writes: []FileWrite{write(".weg/site.toml", "x")}},
	} {
		if made, err := fi.Commit(t.Context(), c); made || err == nil {
			t.Errorf("Commit(%s) = %v, %v; want it refused", c.Message, made, err)
		}
	}
	if n := fastImportCalls(f); n != 0 {
		t.Errorf("fast-import started for refused commits")
	}
}
