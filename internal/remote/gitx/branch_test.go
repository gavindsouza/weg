package gitx

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

// commitOnRef commits files on top of siteRef (a root commit when it does not
// exist) and moves siteRef there, through a scratch index, so HEAD, the index
// and the work tree are left alone.
func commitOnRef(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(t.TempDir(), "index")}
	parent := revOf(t, dir, siteRef)
	if parent != "" {
		gitEnv(t, dir, env, "read-tree", parent)
	}
	for p, data := range files {
		blob, err := realGit(t, dir, data, nil, "hash-object", "-w", "--stdin")
		if err != nil {
			t.Fatal(err)
		}
		gitEnv(t, dir, env, "update-index", "--add", "--cacheinfo", "100644,"+strings.TrimSpace(blob)+","+p)
	}
	args := []string{"commit-tree", "-m", "site"}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	c := strings.TrimSpace(gitEnv(t, dir, nil, append(args, strings.TrimSpace(gitEnv(t, dir, env, "write-tree")))...))
	gitOut(t, dir, "update-ref", siteRef, c)
	return c
}

// commitFiles writes files in dir and commits them on HEAD's branch.
func commitFiles(t *testing.T, dir, msg string, files map[string]string) string {
	t.Helper()
	for p, data := range files {
		writeFile(t, filepath.Join(dir, p), data)
		gitOut(t, dir, "add", "--", p)
	}
	gitOut(t, dir, "commit", "-q", "-m", msg)
	return revOf(t, dir, "HEAD")
}

func assertClean(t *testing.T, dir string) {
	t.Helper()
	if status := gitOut(t, dir, "status", "--porcelain"); status != "" {
		t.Errorf("status after the merge:\n%s", status)
	}
}

func TestMergeFastForwards(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	base := commitFiles(t, dir, "base", map[string]string{"a.json": "{}\n"})
	gitOut(t, dir, "update-ref", siteRef, base)
	site := commitOnRef(t, dir, map[string]string{"a.json": "{\"a\": 1}\n", "b.json": "{}\n"})

	if err := New(run.Exec{}).Merge(t.Context(), dir, siteRef); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if head := revOf(t, dir, "HEAD"); head != site {
		t.Errorf("HEAD is %s, want the fast-forward to %s", head, site)
	}
	if files := treeFiles(t, dir); files["a.json"] != "{\"a\": 1}\n" || files["b.json"] != "{}\n" {
		t.Errorf("work tree after the fast-forward: %q", files)
	}
	assertClean(t, dir)
}

func TestMergeMakesAMergeCommitOverALocalCommit(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	base := commitFiles(t, dir, "base", map[string]string{"a.json": "{}\n", "local.json": "{}\n"})
	gitOut(t, dir, "update-ref", siteRef, base)
	local := commitFiles(t, dir, "local edit", map[string]string{"local.json": "{\"local\": 1}\n"})
	site := commitOnRef(t, dir, map[string]string{"a.json": "{\"site\": 1}\n"})
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "merge.ff")
	t.Setenv("GIT_CONFIG_VALUE_0", "only")

	if err := New(run.Exec{}).Merge(t.Context(), dir, siteRef); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	parents := strings.Fields(gitOut(t, dir, "log", "-1", "--format=%P"))
	if !slices.Equal(parents, []string{local, site}) {
		t.Errorf("merge parents %v, want [%s %s]", parents, local, site)
	}
	if files := treeFiles(t, dir); files["a.json"] != "{\"site\": 1}\n" || files["local.json"] != "{\"local\": 1}\n" {
		t.Errorf("work tree after the merge: %q", files)
	}
	assertClean(t, dir)
}

func TestMergeConflictKeepsGitsConflictState(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	base := commitFiles(t, dir, "base", map[string]string{"a.json": "{}\n"})
	gitOut(t, dir, "update-ref", siteRef, base)
	local := commitFiles(t, dir, "local edit", map[string]string{"a.json": "{\"local\": 1}\n"})
	site := commitOnRef(t, dir, map[string]string{"a.json": "{\"site\": 1}\n"})

	err := New(run.Exec{}).Merge(t.Context(), dir, siteRef)
	e, ok := errors.AsType[*errs.Error](err)
	if !ok || e.Code != errs.CodeGit || !strings.Contains(e.Message, "conflicts") {
		t.Fatalf("Merge error %v, want a git failure naming the conflicts", err)
	}
	if head := revOf(t, dir, "HEAD"); head != local {
		t.Errorf("HEAD is %s, want the local commit %s", head, local)
	}
	if got := revOf(t, dir, "MERGE_HEAD"); got != site {
		t.Errorf("MERGE_HEAD is %q, want %s", got, site)
	}
	if status := gitOut(t, dir, "status", "--porcelain"); status != "UU a.json\n" {
		t.Errorf("status %q, want a.json in conflict", status)
	}
}

func TestMergeFastForwardOnlyIntoAnUnbornBranch(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	branch := gitOut(t, dir, "symbolic-ref", "HEAD")
	site := commitOnRef(t, dir, map[string]string{"custom/a.json": "{}\n"})

	if err := New(run.Exec{}).MergeFastForwardOnly(t.Context(), dir, siteRef); err != nil {
		t.Fatalf("MergeFastForwardOnly: %v", err)
	}
	if head := revOf(t, dir, "HEAD"); head != site {
		t.Errorf("HEAD is %s, want %s", head, site)
	}
	if got := gitOut(t, dir, "symbolic-ref", "HEAD"); got != branch {
		t.Errorf("HEAD names %q, want %q", got, branch)
	}
	if files := treeFiles(t, dir); files["custom/a.json"] != "{}\n" {
		t.Errorf("work tree: %q", files)
	}
	assertClean(t, dir)
}

// git merge --ff-only into an unborn branch refuses an untracked file at a
// path of the tip, even one with the tip's bytes, and leaves the branch
// unborn: a clone must merge before anything is written at those paths.
func TestMergeFastForwardOnlyIntoAnUnbornBranchRefusesAnUntrackedFile(t *testing.T) {
	fastImportEnv(t)
	for _, data := range []string{"{}\n", "{\"local\": 1}\n"} {
		dir := gitRepo(t)
		commitOnRef(t, dir, map[string]string{"a.json": "{}\n"})
		writeFile(t, filepath.Join(dir, "a.json"), data)

		err := New(run.Exec{}).MergeFastForwardOnly(t.Context(), dir, siteRef)
		if err == nil || !strings.Contains(err.Error(), "Untracked working tree file 'a.json' would be overwritten") {
			t.Errorf("untracked %q: error %v, want git's refusal to overwrite a.json", data, err)
		}
		if head := revOf(t, dir, "HEAD"); head != "" {
			t.Errorf("untracked %q: HEAD is born at %s", data, head)
		}
		if files := treeFiles(t, dir); files["a.json"] != data {
			t.Errorf("untracked %q: a.json is now %q", data, files["a.json"])
		}
	}
}

func TestMergeFastForwardOnlyRefusesADivergedBranch(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	base := commitFiles(t, dir, "base", map[string]string{"a.json": "{}\n"})
	gitOut(t, dir, "update-ref", siteRef, base)
	local := commitFiles(t, dir, "local", map[string]string{"b.json": "{}\n"})
	commitOnRef(t, dir, map[string]string{"c.json": "{}\n"})

	if err := New(run.Exec{}).MergeFastForwardOnly(t.Context(), dir, siteRef); err == nil {
		t.Error("MergeFastForwardOnly of a diverged branch succeeded")
	}
	if head := revOf(t, dir, "HEAD"); head != local {
		t.Errorf("HEAD is %s, want %s", head, local)
	}
}

func TestMergeRefusesARevisionReadAsAnOption(t *testing.T) {
	g := New(&run.Fake{})
	for _, merge := range []func() error{
		func() error { return g.Merge(t.Context(), "/x", "--abort") },
		func() error { return g.MergeFastForwardOnly(t.Context(), "/x", "-") },
	} {
		if e, ok := errors.AsType[*errs.Error](merge()); !ok || e.Code != errs.CodeUnsafeArgument {
			t.Errorf("error %v, want %s", e, errs.CodeUnsafeArgument)
		}
	}
}

func TestIsAncestor(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	base := commitFiles(t, dir, "base", map[string]string{"a.json": "{}\n"})
	next := commitFiles(t, dir, "next", map[string]string{"a.json": "{\"a\": 1}\n"})
	g := New(run.Exec{})
	for _, c := range []struct {
		a, b string
		want bool
	}{{base, next, true}, {next, next, true}, {next, base, false}} {
		if got, err := g.IsAncestor(t.Context(), dir, c.a, c.b); got != c.want || err != nil {
			t.Errorf("IsAncestor(%.7s, %.7s) = %v, %v; want %v", c.a, c.b, got, err, c.want)
		}
	}
	if _, err := g.IsAncestor(t.Context(), dir, base, "refs/heads/missing"); err == nil {
		t.Error("IsAncestor of a missing revision gave no error")
	}
	if _, err := g.IsAncestor(t.Context(), dir, "--help", base); err == nil {
		t.Error("IsAncestor took a revision read as an option")
	}
}

func TestRevParse(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	base := commitFiles(t, dir, "base", map[string]string{"a.json": "{}\n"})
	gitOut(t, dir, "update-ref", siteRef, base)
	g := New(run.Exec{})
	if got, ok := g.RevParse(t.Context(), dir, siteRef); !ok || got != base {
		t.Errorf("RevParse(%s) = %q, %v; want %s", siteRef, got, ok, base)
	}
	for _, rev := range []string{"refs/heads/missing", "-q"} {
		if got, ok := g.RevParse(t.Context(), dir, rev); ok || got != "" {
			t.Errorf("RevParse(%q) = %q, %v; want none", rev, got, ok)
		}
	}
}

func TestRemoteRefsListsEachRemotesCopyOfTheBranch(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	base := commitFiles(t, dir, "base", map[string]string{"a.json": "{}\n"})
	for _, ref := range []string{
		"refs/remotes/origin/weg/site/catalog", "refs/remotes/team/weg/site/catalog",
		"refs/remotes/origin/weg/site/catalog2", "refs/remotes/up/weg/site/other",
		"refs/remotes/a/b/weg/site/catalog", siteRef,
	} {
		gitOut(t, dir, "update-ref", ref, base)
	}
	g := New(run.Exec{})
	refs, err := g.RemoteRefs(t.Context(), dir, "weg/site/catalog")
	want := []Ref{{"refs/remotes/origin/weg/site/catalog", base}, {"refs/remotes/team/weg/site/catalog", base}}
	if err != nil || !slices.Equal(refs, want) {
		t.Errorf("RemoteRefs = %v, %v; want %v", refs, err, want)
	}
	if refs, err := g.RemoteRefs(t.Context(), dir, "weg/site/none"); err != nil || len(refs) != 0 {
		t.Errorf("RemoteRefs of an unknown branch = %v, %v; want none", refs, err)
	}
	for _, bad := range []string{"", "weg/site/*", "/weg", "weg/site/[a]"} {
		if _, err := g.RemoteRefs(t.Context(), dir, bad); err == nil {
			t.Errorf("RemoteRefs(%q) took a pattern", bad)
		}
	}
}

func TestCreateRefRefusesAnExistingRef(t *testing.T) {
	fastImportEnv(t)
	for _, format := range []string{"sha1", "sha256"} {
		dir := t.TempDir()
		gitOut(t, dir, "init", "-q", "--object-format="+format, ".")
		base := commitFiles(t, dir, "base", map[string]string{"a.json": "{}\n"})
		g := New(run.Exec{})
		if err := g.CreateRef(t.Context(), dir, siteRef, base); err != nil {
			t.Fatalf("%s: CreateRef: %v", format, err)
		}
		if got := revOf(t, dir, siteRef); got != base {
			t.Errorf("%s: %s is at %q, want %s", format, siteRef, got, base)
		}
		next := commitFiles(t, dir, "next", map[string]string{"a.json": "{\"a\": 1}\n"})
		if err := g.CreateRef(t.Context(), dir, siteRef, next); err == nil {
			t.Errorf("%s: CreateRef over an existing ref succeeded", format)
		}
		if got := revOf(t, dir, siteRef); got != base {
			t.Errorf("%s: %s moved to %s", format, siteRef, got)
		}
	}
	if err := New(&run.Fake{}).CreateRef(t.Context(), "/x", "weg/site/catalog", testStart); err == nil {
		t.Error("CreateRef took a short ref name")
	}
}

func TestDirtyPathsReportsStagedUnstagedAndUntrackedInTheList(t *testing.T) {
	fastImportEnv(t)
	top := gitRepo(t)
	for _, prefix := range []string{"", "exports/catalog/"} {
		dir := filepath.Join(top, prefix)
		files := map[string]string{}
		for _, p := range []string{"staged.json", "unstaged.json", "clean.json", "outside.json", "a1.json", "a[1].json"} {
			files[prefix+p] = "{}\n"
		}
		commitFiles(t, top, "base "+prefix, files)
		writeFile(t, filepath.Join(dir, "staged.json"), "{\"s\": 1}\n")
		gitOut(t, dir, "add", "staged.json")
		writeFile(t, filepath.Join(dir, "unstaged.json"), "{\"u\": 1}\n")
		writeFile(t, filepath.Join(dir, "custom", "deep", "new.json"), "{}\n")
		writeFile(t, filepath.Join(dir, "outside.json"), "{\"o\": 1}\n")
		writeFile(t, filepath.Join(dir, "a1.json"), "{\"glob\": 1}\n")
		writeFile(t, filepath.Join(dir, "untracked-outside.json"), "{}\n")

		got, err := New(run.Exec{}).DirtyPaths(t.Context(), dir,
			[]string{"staged.json", "unstaged.json", "clean.json", "custom", "a[1].json", "missing.json"})
		want := []string{"custom/deep/new.json", "staged.json", "unstaged.json"}
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("prefix %q: DirtyPaths = %q, %v; want %q", prefix, got, err, want)
		}
		gitOut(t, top, "add", ".")
		gitOut(t, top, "commit", "-q", "-m", "clean "+prefix)
	}
}

func TestDirtyPathsWithoutPathsRunsNothing(t *testing.T) {
	f := &run.Fake{}
	if got, err := New(f).DirtyPaths(t.Context(), "/x", nil); got != nil || err != nil {
		t.Errorf("DirtyPaths(nil) = %q, %v", got, err)
	}
	if calls := f.Calls(); len(calls) != 0 {
		t.Errorf("DirtyPaths(nil) ran %v", calls)
	}
}

func TestDirtyPathsSplitsALongPathList(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	commitFiles(t, dir, "base", map[string]string{"a.json": "{}\n"})
	var paths, want []string
	long := strings.Repeat("x", 200)
	for i := range 2000 {
		p := filepath.Join(long, strings.Repeat("y", i%7)+string(rune('a'+i%26))+strings.Repeat("0", i/26)+".json")
		paths = append(paths, p)
		if i%500 == 0 {
			writeFile(t, filepath.Join(dir, p), "{}\n")
			want = append(want, p)
		}
	}
	slices.Sort(want)
	got, err := New(run.Exec{}).DirtyPaths(t.Context(), dir, paths)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("DirtyPaths = %q, %v; want %q", got, err, want)
	}
}

func TestChunkArgsStaysWithinTheBudget(t *testing.T) {
	args := []string{"aaaa", "bb", "cccccccccc", "d", "e"}
	got := chunkArgs(args, 8)
	want := [][]string{{"aaaa", "bb"}, {"cccccccccc"}, {"d", "e"}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("chunkArgs = %q, want %q", got, want)
	}
	if got := chunkArgs(nil, 8); len(got) != 1 || len(got[0]) != 0 {
		t.Errorf("chunkArgs(nil) = %q", got)
	}
}

func TestCheckBranchName(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	g := New(run.Exec{})
	for _, name := range []string{"weg/site/catalog", "weg/site/my_site", "weg/site/a-b.c"} {
		if err := g.CheckBranchName(t.Context(), dir, name); err != nil {
			t.Errorf("CheckBranchName(%q) = %v, want it accepted", name, err)
		}
	}
	for _, name := range []string{
		"", "-x", "weg/site/a..b", "weg/site/x.lock", "weg/site/a b", "weg/site/@{-1}", "weg/site/",
	} {
		err := g.CheckBranchName(t.Context(), dir, name)
		if e, ok := errors.AsType[*errs.Error](err); !ok || e.Code != errs.CodeUnsafeArgument {
			t.Errorf("CheckBranchName(%q) = %v, want it refused", name, err)
		}
	}
}

// RecordMerge keeps HEAD's files except the ones it takes from the site
// branch and drops, in a merge commit with both parents and the given
// date and message, never signed.
func TestRecordMergeTakesAndDropsOnlyTheNamedPaths(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	base := commitFiles(t, dir, "base", map[string]string{
		"a.json": "{}\n", "b.json": "{}\n", "c.json": "{}\n", "sub/d.json": "{}\n",
	})
	gitOut(t, dir, "update-ref", siteRef, base)
	local := commitFiles(t, dir, "local edits", map[string]string{
		"a.json": "{\"local\": 1}\n", "b.json": "{\"local\": 1}\n", "sub/d.json": "{\"local\": 1}\n",
	})
	site := commitOnRef(t, dir, map[string]string{"a.json": "{\"site\": 1}\n", "b.json": "{\"site\": 1}\n"})
	gitOut(t, dir, "config", "commit.gpgSign", "true")

	const date = "2026-12-07T10:00:00+01:00"
	err := New(run.Exec{}).RecordMerge(t.Context(), dir, site, date, "Merge site",
		[]string{"b.json"}, []string{"c.json", "gone.json"}, nil)
	if err != nil {
		t.Fatalf("RecordMerge: %v", err)
	}
	parents := strings.Fields(gitOut(t, dir, "log", "-1", "--format=%P"))
	if !slices.Equal(parents, []string{local, site}) {
		t.Errorf("merge parents %v, want [%s %s]", parents, local, site)
	}
	files := treeFiles(t, dir)
	if files["a.json"] != "{\"local\": 1}\n" || files["b.json"] != "{\"site\": 1}\n" ||
		files["sub/d.json"] != "{\"local\": 1}\n" {
		t.Errorf("work tree after the merge: %q", files)
	}
	if _, ok := files["c.json"]; ok {
		t.Errorf("c.json is still in the work tree")
	}
	if got := gitOut(t, dir, "log", "-1", "--format=%aI %cI %s"); got != date+" "+date+" Merge site\n" {
		t.Errorf("merge commit %q", got)
	}
	assertClean(t, dir)
}

// From a subdirectory of the work tree, the paths RecordMerge takes,
// drops and writes are relative to it.
func TestRecordMergeFromASubdirectory(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	base := commitFiles(t, dir, "base", map[string]string{
		"sub/a.json": "{}\n", "sub/b.json": "{}\n", "sub/c.json": "{}\n", "a.json": "{}\n", "b.json": "{}\n",
	})
	gitOut(t, dir, "update-ref", siteRef, base)
	site := commitOnRef(t, dir, map[string]string{"sub/a.json": "{\"site\": 1}\n", "a.json": "{\"site\": 1}\n"})

	err := New(run.Exec{}).RecordMerge(t.Context(), filepath.Join(dir, "sub"), site, "2026-12-07T10:00:00Z",
		"Merge site", []string{"a.json"}, []string{"b.json"}, []FileWrite{{Path: "c.json", Data: []byte("{\"both\": 1}\n")}})
	if err != nil {
		t.Fatalf("RecordMerge: %v", err)
	}
	files := treeFiles(t, dir)
	if files["sub/a.json"] != "{\"site\": 1}\n" || files["a.json"] != "{}\n" || files["b.json"] != "{}\n" ||
		files["sub/c.json"] != "{\"both\": 1}\n" {
		t.Errorf("work tree after the merge: %q", files)
	}
	if _, ok := files["sub/b.json"]; ok {
		t.Errorf("sub/b.json is still in the work tree")
	}
	assertClean(t, dir)
}

// A RecordMerge that fails, here on a path the site branch lacks, aborts
// the merge: HEAD, the index and the work tree are as before.
func TestRecordMergeFailureAbortsTheMerge(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	base := commitFiles(t, dir, "base", map[string]string{"a.json": "{}\n"})
	gitOut(t, dir, "update-ref", siteRef, base)
	local := commitFiles(t, dir, "local edit", map[string]string{"a.json": "{\"local\": 1}\n"})
	site := commitOnRef(t, dir, map[string]string{"a.json": "{\"site\": 1}\n"})
	before := stateOf(t, dir)

	err := New(run.Exec{}).RecordMerge(t.Context(), dir, site, "2026-12-07T10:00:00Z", "Merge site",
		[]string{"a.json", "missing.json"}, nil, nil)
	if e, ok := errors.AsType[*errs.Error](err); !ok || e.Code != errs.CodeGit {
		t.Fatalf("RecordMerge error %v, want a git failure", err)
	}
	if head := revOf(t, dir, "HEAD"); head != local {
		t.Errorf("HEAD is %s, want %s", head, local)
	}
	if got := revOf(t, dir, "MERGE_HEAD"); got != "" {
		t.Errorf("MERGE_HEAD is %s, want the merge aborted", got)
	}
	if after := stateOf(t, dir); after != before {
		t.Errorf("repository changed:\nbefore %+v\nafter  %+v", before, after)
	}
}

// RecordMerge's merge and commit run no hooks, sign nothing and never
// stash, and the commit carries the date as both author and committer
// date.
func TestRecordMergeArgs(t *testing.T) {
	t.Parallel()
	f := &run.Fake{}
	f.Register(`^git merge `, "", 0)
	f.Register(`^git rev-parse --show-toplevel --show-prefix$`, "/w\n\n", 0)
	f.Register(`^git checkout `, "", 0)
	f.Register(`^git rm `, "", 0)
	f.Register(`^git commit `, "", 0)
	err := New(f).RecordMerge(t.Context(), "/w", "abc123", "2026-12-07T10:00:00Z", "Merge it",
		[]string{"a.json"}, []string{"b.json"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	calls := f.Calls()
	if len(calls) != 6 {
		t.Fatalf("got %d calls, want 6: %+v", len(calls), calls)
	}
	checkArgs(t, calls[0], "merge", "--quiet", "--no-edit", "--no-verify", "--no-gpg-sign", "--no-autostash",
		"--no-ff", "--no-commit", "-s", "ours", "abc123")
	checkArgs(t, calls[2], "checkout", "-q", "abc123", "--pathspec-from-file=-", "--pathspec-file-nul")
	checkArgs(t, calls[4], "rm", "-q", "--ignore-unmatch", "--pathspec-from-file=-", "--pathspec-file-nul")
	commit := calls[5]
	checkCmd(t, commit, "/w")
	checkArgs(t, commit, "commit", "--quiet", "--no-verify", "--no-gpg-sign", "--date=2026-12-07T10:00:00Z",
		"--message=Merge it")
	if !slices.Contains(commit.Env, "GIT_COMMITTER_DATE=2026-12-07T10:00:00Z") {
		t.Error("the commit's Env lacks GIT_COMMITTER_DATE")
	}
	f.Verify(t)
}

func TestAheadBehind(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	base := commitFiles(t, dir, "base", map[string]string{"a.json": "{}\n"})
	gitOut(t, dir, "update-ref", siteRef, base)
	g := New(run.Exec{})
	if a, b, err := g.AheadBehind(t.Context(), dir, siteRef, "HEAD"); err != nil || a != 0 || b != 0 {
		t.Fatalf("level: ahead %d, behind %d, %v; want 0, 0", a, b, err)
	}
	commitFiles(t, dir, "one", map[string]string{"b.json": "{}\n"})
	commitFiles(t, dir, "two", map[string]string{"c.json": "{}\n"})
	commitOnRef(t, dir, map[string]string{"s.json": "{}\n"})
	if a, b, err := g.AheadBehind(t.Context(), dir, siteRef, "HEAD"); err != nil || a != 2 || b != 1 {
		t.Errorf("ahead %d, behind %d, %v; want 2, 1", a, b, err)
	}
	if _, _, err := g.AheadBehind(t.Context(), dir, "--all", "HEAD"); err == nil {
		t.Error("an option as the base was accepted")
	}
}

func TestStatusEntries(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	commitFiles(t, dir, "base", map[string]string{
		"sub/mod.json": "{}\n", "sub/gone.json": "{}\n", "sub/del.json": "{}\n", "top.json": "{}\n",
	})
	writeFile(t, filepath.Join(dir, "sub", "mod.json"), "{\"a\": 1}\n")
	writeFile(t, filepath.Join(dir, "sub", "new.json"), "{}\n")
	writeFile(t, filepath.Join(dir, "sub", "added.json"), "{}\n")
	gitOut(t, dir, "add", "--", "sub/added.json")
	gitOut(t, dir, "rm", "-q", "--", "sub/gone.json")
	if err := os.Remove(filepath.Join(dir, "sub", "del.json")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "top.json"), "{\"t\": 1}\n")

	got, err := New(run.Exec{}).StatusEntries(t.Context(), filepath.Join(dir, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	want := []StatusEntry{
		{"added.json", "added"},
		{"del.json", "deleted"},
		{"gone.json", "deleted"},
		{"mod.json", "modified"},
		{"new.json", "untracked"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("entries below sub = %v, want %v", got, want)
	}
	all, err := New(run.Exec{}).StatusEntries(t.Context(), dir)
	if err != nil || len(all) != 6 {
		t.Errorf("entries at the top = %v, %v; want 6", all, err)
	}
}

func TestStatusState(t *testing.T) {
	t.Parallel()
	for xy, want := range map[string]string{
		"??": "untracked", "UU": "conflicted", "AA": "conflicted", "DD": "conflicted", "AU": "conflicted",
		" D": "deleted", "D ": "deleted", "AD": "deleted", "A ": "added", "AM": "added",
		" M": "modified", "M ": "modified", "MM": "modified",
	} {
		if got := statusState(xy); got != want {
			t.Errorf("statusState(%q) = %q, want %q", xy, got, want)
		}
	}
}
