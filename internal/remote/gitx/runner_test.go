package gitx

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

const literalPathspecs = "GIT_LITERAL_PATHSPECS=1"

// onlyCall returns the one call f recorded and checks that it ran git in
// /w with literal pathspecs.
func onlyCall(t *testing.T, f *run.Fake) run.Cmd {
	t.Helper()
	calls := f.Calls()
	if len(calls) != 1 {
		t.Fatalf("got %d calls, want 1: %+v", len(calls), calls)
	}
	checkCmd(t, calls[0], "/w")
	return calls[0]
}

func checkCmd(t *testing.T, c run.Cmd, dir string) {
	t.Helper()
	if c.Name != "git" {
		t.Errorf("Name = %q, want git", c.Name)
	}
	if c.Dir != dir {
		t.Errorf("Dir = %q, want %q", c.Dir, dir)
	}
	if !slices.Contains(c.Env, literalPathspecs) {
		t.Errorf("Env lacks %s", literalPathspecs)
	}
}

func checkArgs(t *testing.T, c run.Cmd, want ...string) {
	t.Helper()
	if !slices.Equal(c.Args, want) {
		t.Errorf("Args = %q, want %q", c.Args, want)
	}
}

func TestGitRunArgs(t *testing.T) {
	t.Parallel()
	f := &run.Fake{}
	f.Register(`^git add -A -- \.$`, "", 0)
	if err := New(f).Run(t.Context(), "/w", "add", "-A", "--", "."); err != nil {
		t.Fatal(err)
	}
	c := onlyCall(t, f)
	checkArgs(t, c, "add", "-A", "--", ".")
	if c.Stdout == nil || c.Stdout != c.Stderr {
		t.Error("Run must send stdout and stderr to one buffer")
	}
	f.Verify(t)
}

func TestGitRunFailureCarriesOutput(t *testing.T) {
	t.Parallel()
	f := &run.Fake{}
	f.Register(`^git rm`, "fatal: pathspec did not match\n", 128)
	err := New(f).Run(t.Context(), "/w", "rm", "-q", "--", "x")
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeGit {
		t.Fatalf("err = %v, want an *errs.Error with code %q", err, errs.CodeGit)
	}
	if e.Message != "git rm failed: fatal: pathspec did not match" {
		t.Errorf("Message = %q", e.Message)
	}
	var exit *run.ExitError
	if !errors.As(err, &exit) || exit.Code != 128 {
		t.Errorf("cause = %v, want exit status 128", err)
	}
	f.Verify(t)
}

func TestGitRunFailureWithoutOutput(t *testing.T) {
	t.Parallel()
	f := &run.Fake{}
	f.Register(`^git commit`, "", 1)
	err := New(f).Run(t.Context(), "/w", "commit")
	var e *errs.Error
	if !errors.As(err, &e) || e.Message != "git commit failed" {
		t.Fatalf("err = %v, want message %q", err, "git commit failed")
	}
	f.Verify(t)
}

func TestGitOutputAndInputArgs(t *testing.T) {
	t.Parallel()
	f := &run.Fake{}
	f.Register(`^git status --porcelain -- \.$`, " M a.json\n", 0)
	f.Register(`^git cat-file --batch$`, "blob\n", 0)
	g := New(f)
	out, err := g.Output(t.Context(), "/w", "status", "--porcelain", "--", ".")
	if err != nil || string(out) != " M a.json\n" {
		t.Fatalf("Output = %q, %v", out, err)
	}
	out, err = g.Input(t.Context(), "/w", strings.NewReader("HEAD:a.json\n"), "cat-file", "--batch")
	if err != nil || string(out) != "blob\n" {
		t.Fatalf("Input = %q, %v", out, err)
	}
	calls := f.Calls()
	for _, c := range calls {
		checkCmd(t, c, "/w")
	}
	checkArgs(t, calls[0], "status", "--porcelain", "--", ".")
	checkArgs(t, calls[1], "cat-file", "--batch")
	if got := readAll(t, calls[1].Stdin); got != "HEAD:a.json\n" {
		t.Errorf("Input stdin = %q", got)
	}
	f.Verify(t)
}

func TestGitOutputFailure(t *testing.T) {
	t.Parallel()
	f := &run.Fake{}
	f.Register(`^git ls-tree`, "", 128)
	_, err := New(f).Output(t.Context(), "/w", "ls-tree", "-r", "HEAD")
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeGit || e.Message != "git ls-tree failed" {
		t.Fatalf("err = %v, want %q with code %q", err, "git ls-tree failed", errs.CodeGit)
	}
	f.Verify(t)
}

func TestGitRunPathsPrefixesAndPassesPathsOnStdin(t *testing.T) {
	t.Parallel()
	f := &run.Fake{}
	f.Register(`^git rev-parse --show-toplevel --show-prefix$`, "/top\nsub/\n", 0)
	f.Register(`^git rm -q -f --ignore-unmatch --pathspec-from-file=- --pathspec-file-nul$`, "", 0)
	err := New(f).RunPaths(t.Context(), "/top/sub", []string{"a", "b"}, "rm", "-q", "-f", "--ignore-unmatch")
	if err != nil {
		t.Fatal(err)
	}
	calls := f.Calls()
	if len(calls) != 2 {
		t.Fatalf("got %d calls, want 2", len(calls))
	}
	checkCmd(t, calls[0], "/top/sub")
	checkCmd(t, calls[1], "/top")
	if got := readAll(t, calls[1].Stdin); got != "sub/a\x00sub/b" {
		t.Errorf("stdin = %q, want %q", got, "sub/a\x00sub/b")
	}
	f.Verify(t)
}

func TestGitRunPathsAtTopOfWorkTree(t *testing.T) {
	t.Parallel()
	f := &run.Fake{}
	f.Register(`^git rev-parse`, "/top\n\n", 0)
	f.Register(`^git checkout`, "", 0)
	if err := New(f).RunPaths(t.Context(), "/top", []string{"a.json"}, "checkout", "-q", "HEAD"); err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, f.Calls()[1].Stdin); got != "a.json" {
		t.Errorf("stdin = %q, want %q", got, "a.json")
	}
	f.Verify(t)
}

func TestGitHead(t *testing.T) {
	t.Parallel()
	f := &run.Fake{}
	f.Register(`^git rev-parse --verify --quiet HEAD\^\{commit\}$`, "abc123\n", 0)
	if got := New(f).Head(t.Context(), "/w"); got != "abc123" {
		t.Errorf("Head = %q, want abc123", got)
	}
	onlyCall(t, f)
	f.Verify(t)

	unborn := &run.Fake{}
	unborn.Register(`^git rev-parse`, "", 1)
	if got := New(unborn).Head(t.Context(), "/w"); got != "" {
		t.Errorf("Head on an unborn branch = %q, want empty", got)
	}
	unborn.Verify(t)
}

func TestGitHasStaged(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		code    int
		staged  bool
		wantErr bool
	}{
		{code: 0, staged: false},
		{code: 1, staged: true},
		{code: 2, wantErr: true},
	} {
		f := &run.Fake{}
		f.Register(`^git diff --cached --quiet -- a\.json b\.json$`, "", tc.code)
		staged, err := New(f).HasStaged(t.Context(), "/w", "a.json", "b.json")
		if staged != tc.staged || (err != nil) != tc.wantErr {
			t.Errorf("exit %d: HasStaged = %v, %v; want %v, error %v", tc.code, staged, err, tc.staged, tc.wantErr)
		}
		onlyCall(t, f)
		f.Verify(t)
	}
}

func TestGitHasStagedWholeIndex(t *testing.T) {
	t.Parallel()
	f := &run.Fake{}
	f.Register(`^git diff --cached --quiet$`, "", 0)
	if _, err := New(f).HasStaged(t.Context(), "/w"); err != nil {
		t.Fatal(err)
	}
	f.Verify(t)
}

func TestGitCommitAuthoredArgs(t *testing.T) {
	t.Parallel()
	f := &run.Fake{}
	f.Register(`^git commit`, "", 0)
	err := New(f).CommitAuthored(t.Context(), "/w", "Alice <a@b>", "2026-01-02T03:04:05+05:30", "Update ToDo", "a.json")
	if err != nil {
		t.Fatal(err)
	}
	c := onlyCall(t, f)
	checkArgs(t, c, "commit", "--quiet", "--no-verify", "--author=Alice <a@b>",
		"--date=2026-01-02T03:04:05+05:30", "--message=Update ToDo", "--only", "--", "a.json")
	if !slices.Contains(c.Env, "GIT_COMMITTER_DATE=2026-01-02T03:04:05+05:30") {
		t.Error("Env lacks GIT_COMMITTER_DATE")
	}
	f.Verify(t)
}

func TestGitCommitAuthoredWithoutAuthorDateOrPaths(t *testing.T) {
	t.Parallel()
	f := &run.Fake{}
	f.Register(`^git commit`, "", 0)
	if err := New(f).CommitAuthored(t.Context(), "/w", "", "", "Snapshot"); err != nil {
		t.Fatal(err)
	}
	c := onlyCall(t, f)
	checkArgs(t, c, "commit", "--quiet", "--no-verify", "--message=Snapshot")
	if last := c.Env[len(c.Env)-1]; last != literalPathspecs {
		t.Errorf("Env ends with %q, want nothing added after %s without a date", last, literalPathspecs)
	}
	f.Verify(t)
}

func TestGitCommitArgs(t *testing.T) {
	t.Parallel()
	f := &run.Fake{}
	f.Register(`^git commit`, "", 0)
	g := New(f)
	if err := g.Commit(t.Context(), "/w", "Pull from site", "."); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(t.Context(), "/w", "Initial"); err != nil {
		t.Fatal(err)
	}
	calls := f.Calls()
	checkCmd(t, calls[0], "/w")
	checkArgs(t, calls[0], "commit", "--message=Pull from site", "--", ".")
	checkArgs(t, calls[1], "commit", "--message=Initial")
	f.Verify(t)
}

func TestGitRevisionHelperArgs(t *testing.T) {
	t.Parallel()
	f := &run.Fake{}
	f.Register(`^git rev-parse --verify --quiet abc\^\{commit\}$`, "", 0)
	f.Register(`^git ls-tree -r -z --name-only abc$`, "a.json\x00", 0)
	f.Register(`^git ls-tree -r -z HEAD$`, "", 0)
	f.Register(`^git reset -q --soft abc$`, "", 0)
	f.Register(`^git rev-parse --show-toplevel`, "/w\n\n", 0)
	f.Register(`^git checkout -q abc --pathspec-from-file=- --pathspec-file-nul$`, "", 0)
	f.Register(`^git diff --name-only -z --relative --diff-filter=D abc def -- \.$`, "", 0)
	f.Register(`^git diff --name-only -z --relative abc -- \.$`, "", 0)
	g, ctx := New(f), t.Context()

	if !g.IsCommit(ctx, "/w", "abc") {
		t.Error("IsCommit = false, want true")
	}
	if out, err := g.ListTree(ctx, "/w", "abc", true); err != nil || string(out) != "a.json\x00" {
		t.Errorf("ListTree = %q, %v", out, err)
	}
	if _, err := g.ListTree(ctx, "/w", "HEAD", false); err != nil {
		t.Error(err)
	}
	if err := g.ResetSoft(ctx, "/w", "abc"); err != nil {
		t.Error(err)
	}
	if err := g.CheckoutPaths(ctx, "/w", "abc", []string{"a.json"}); err != nil {
		t.Error(err)
	}
	if _, err := g.DiffNameOnly(ctx, "/w", "D", "abc", "def"); err != nil {
		t.Error(err)
	}
	if _, err := g.DiffNameOnly(ctx, "/w", "", "abc"); err != nil {
		t.Error(err)
	}
	for _, c := range f.Calls() {
		checkCmd(t, c, "/w")
	}
	f.Verify(t)
}

func TestGitDataNeverReadAsOption(t *testing.T) {
	t.Parallel()
	f := &run.Fake{}
	f.Register(`^git commit`, "", 0)
	g := New(f)
	if err := g.CommitAuthored(t.Context(), "/w", "-x <a@b>", "", "--amend", "a.json"); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(t.Context(), "/w", "--amend"); err != nil {
		t.Fatal(err)
	}
	calls := f.Calls()
	checkArgs(t, calls[0], "commit", "--quiet", "--no-verify", "--author=-x <a@b>", "--message=--amend",
		"--only", "--", "a.json")
	checkArgs(t, calls[1], "commit", "--message=--amend")
	for _, c := range calls {
		for _, arg := range c.Args {
			if arg == "-x <a@b>" || arg == "--amend" {
				t.Errorf("%q passed as an argument of its own in %q", arg, c.Args)
			}
		}
	}
	f.Verify(t)
}

func TestGitRefusesRevisionsReadAsOptions(t *testing.T) {
	t.Parallel()
	for _, rev := range []string{"-x", "--output=/tmp/x", ""} {
		f := &run.Fake{}
		g, ctx := New(f), t.Context()
		calls := map[string]error{}
		_, calls["ListTree"] = g.ListTree(ctx, "/w", rev, true)
		calls["ResetSoft"] = g.ResetSoft(ctx, "/w", rev)
		calls["CheckoutPaths"] = g.CheckoutPaths(ctx, "/w", rev, []string{"a.json"})
		_, calls["DiffNameOnly"] = g.DiffNameOnly(ctx, "/w", "D", "abc", rev)
		for name, err := range calls {
			var e *errs.Error
			if !errors.As(err, &e) || e.Code != errs.CodeUnsafeArgument {
				t.Errorf("%s(%q) = %v, want an *errs.Error with code %q", name, rev, err, errs.CodeUnsafeArgument)
			}
		}
		if g.IsCommit(ctx, "/w", rev) {
			t.Errorf("IsCommit(%q) = true, want false", rev)
		}
		if n := len(f.Calls()); n != 0 {
			t.Errorf("rev %q: runner called %d times, want none", rev, n)
		}
	}
}

func TestGitCommitsThroughRealGit(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Weg Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Weg Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	dir, ctx, g := t.TempDir(), t.Context(), New(run.Exec{})

	if err := g.Run(ctx, dir, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sales_[old].json", "sales_o.json", "-rf.json"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.Run(ctx, dir, "add", "--", "-rf.json"); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(ctx, dir, "Initial"); err != nil {
		t.Fatal(err)
	}
	if err := g.Run(ctx, dir, "add", "--", "sales_[old].json", "sales_o.json"); err != nil {
		t.Fatal(err)
	}
	const date = "2026-01-02T03:04:05+05:30"
	err := g.CommitAuthored(ctx, dir, "Alice <alice@example.com>", date, "Update Sales", "sales_[old].json")
	if err != nil {
		t.Fatal(err)
	}

	out, err := g.Output(ctx, dir, "log", "-1", "--format=%an|%ae|%aI|%cI")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(string(out)), "Alice|alice@example.com|"+date+"|"+date; got != want {
		t.Errorf("last commit = %q, want %q", got, want)
	}
	out, err = g.ListTree(ctx, dir, "HEAD", true)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	if want := []string{"-rf.json", "sales_[old].json"}; !slices.Equal(got, want) {
		t.Errorf("HEAD tree = %q, want %q: a glob pathspec would also commit sales_o.json", got, want)
	}
	staged, err := g.HasStaged(ctx, dir, "sales_o.json")
	if err != nil || !staged {
		t.Errorf("HasStaged(sales_o.json) = %v, %v; want it still staged", staged, err)
	}
}

func readAll(t *testing.T, r io.Reader) string {
	t.Helper()
	if r == nil {
		return ""
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
