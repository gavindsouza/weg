package gitx

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/gavindsouza/weg/internal/run"
)

// fastImportEnv isolates git from the user's config and fixes the
// identities and dates git var reports.
func fastImportEnv(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_COMMITTER_NAME": "Replay Committer", "GIT_COMMITTER_EMAIL": "committer@example.com",
		"GIT_COMMITTER_DATE": "1780294500 +0545",
		"GIT_AUTHOR_NAME":    "Replay Author", "GIT_AUTHOR_EMAIL": "author@example.com",
		"GIT_AUTHOR_DATE": "1780294500 +0545",
	} {
		t.Setenv(k, v)
	}
}

// teeRunner runs real processes and keeps a copy of every stream written.
type teeRunner struct {
	run.Exec
	mu sync.Mutex
	in bytes.Buffer
}

func (r *teeRunner) Stream(ctx context.Context, c run.Cmd) (run.Stream, error) {
	s, err := r.Exec.Stream(ctx, c)
	if err != nil {
		return nil, err
	}
	return teeStream{Stream: s, r: r}, nil
}

func (r *teeRunner) input() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.in.String()
}

type teeStream struct {
	run.Stream
	r *teeRunner
}

func (s teeStream) Write(p []byte) (int, error) {
	s.r.mu.Lock()
	s.r.in.Write(p)
	s.r.mu.Unlock()
	return s.Stream.Write(p)
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := realGit(t, dir, "", nil, args...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

// assertNoReplayLeft checks that nothing of a replay is left in the
// repository at dir: no scratch ref and no fast-import crash report.
func assertNoReplayLeft(t *testing.T, dir string) {
	t.Helper()
	if refs := gitOut(t, dir, "for-each-ref", "refs/weg"); refs != "" {
		t.Errorf("refs left under refs/weg:\n%s", refs)
	}
	if crashes, _ := filepath.Glob(filepath.Join(dir, ".git", "fast_import_crash_*")); len(crashes) > 0 {
		t.Errorf("fast-import left crash reports: %v", crashes)
	}
}

func write(path, data string) FileWrite {
	return FileWrite{Path: path, Mode: ModeFile, Data: []byte(data)}
}

func TestFastImportAbortLeavesUnbornBranch(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	fi := New(run.Exec{}).FastImport(dir, "")
	for _, c := range []ReplayCommit{
		{
			Author: "Jane <jane@x>", Date: "2026-06-01T12:00:00+05:45", Message: "Add a",
			Writes: []FileWrite{write("custom/a b.json", "{}\n")},
		},
		{Message: "Move a", Removed: []string{"custom/a b.json"}, Writes: []FileWrite{write("custom/c.json", "{}")}},
	} {
		if made, err := fi.Commit(t.Context(), c); !made || err != nil {
			t.Fatalf("Commit(%s) = %v, %v; want a commit", c.Message, made, err)
		}
	}
	for range 2 {
		if err := fi.Abort(t.Context()); err != nil {
			t.Fatalf("Abort: %v", err)
		}
	}
	assertNoReplayLeft(t, dir)
	if _, err := realGit(t, dir, "", nil, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
		t.Error("HEAD is born after Abort")
	}
	if files := gitOut(t, dir, "ls-files", "--stage"); files != "" {
		t.Errorf("index after Abort:\n%s", files)
	}
	if _, err := fi.Commit(t.Context(), ReplayCommit{Writes: []FileWrite{write("x.json", "x")}}); err == nil {
		t.Error("Commit after Abort succeeded")
	}
}

const testStart = "1111111111111111111111111111111111111111"

// startFake answers the first Commit's reads for a start tree holding
// dir/a.json and f.json, plus the author and fast-import calls of a commit
// that is made.
func startFake() *run.Fake {
	f := &run.Fake{}
	f.Register(`^git rev-parse --show-prefix$`, "\n", 0)
	f.Register(`^git config `, "", 1)
	f.Register(`^git var GIT_COMMITTER_IDENT$`, "C <c@x> 1780294500 +0545\n", 0)
	f.Register(`^git ls-tree -r -z `+testStart+`$`,
		"100644 blob aaaa\tdir/a.json\x00100644 blob bbbb\tf.json\x00", 0)
	f.Register(`^git cat-file --batch$`, "aaaa blob 3\n{}\n\nbbbb blob 2\nhi\n", 0)
	f.Register(`^git var GIT_AUTHOR_IDENT$`, "A <a@x> 1780294500 +0545\n", 0)
	f.Register(`^git fast-import `, "", 0)
	return f
}

func fastImportCalls(f *run.Fake) int {
	n := 0
	for _, c := range f.Calls() {
		if len(c.Args) > 0 && c.Args[0] == "fast-import" {
			n++
		}
	}
	return n
}

func TestFastImportSkipsCommitsThatChangeNothing(t *testing.T) {
	t.Parallel()
	f := startFake()
	fi := New(f).FastImport("/export", testStart)
	for _, c := range []ReplayCommit{
		{Message: "same bytes", Writes: []FileWrite{write("dir/a.json", "{}\n")}},
		{Message: "missing", Removed: []string{"missing.json"}},
		{Message: "nothing"},
		{Message: "remove and write back", Removed: []string{"f.json"}, Writes: []FileWrite{write("f.json", "hi")}},
	} {
		if made, err := fi.Commit(t.Context(), c); made || err != nil {
			t.Errorf("Commit(%s) = %v, %v; want no commit", c.Message, made, err)
		}
	}
	if err := fi.Abort(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := fastImportCalls(f); n != 0 {
		t.Errorf("fast-import started %d times for commits that change nothing", n)
	}
	if n := len(f.Calls()); n != 5 {
		t.Errorf("%d git calls, want the 5 reads of the first Commit: %v", n, f.Calls())
	}
}

func TestFastImportRefusesWhatGitCommitCouldNotMake(t *testing.T) {
	t.Parallel()
	f := startFake()
	fi := New(f).FastImport("/export", testStart)
	for _, c := range []ReplayCommit{
		{Message: "remove a directory", Removed: []string{"dir"}},
		{Message: "write onto a directory", Writes: []FileWrite{write("dir", "x")}},
		{Message: "write under a file", Writes: []FileWrite{write("f.json/x", "x")}},
		{Message: "undone removal", Removed: []string{"f.json"}, Writes: []FileWrite{write("dir", "x")}},
		{Message: "file to dir in one", Removed: []string{"f.json"}, Writes: []FileWrite{write("f.json/x", "x")}},
		{Message: "mode", Writes: []FileWrite{{Path: "x.sh", Mode: 0o100755, Data: []byte("x")}}},
		{Message: "escape", Writes: []FileWrite{write("../x.json", "x")}},
		{Message: "hidden", Removed: []string{".weg/site.toml"}},
		{Message: "newline", Writes: []FileWrite{write("a\nb.json", "x")}},
		{Message: "author", Author: "nobody", Writes: []FileWrite{write("new.json", "x")}},
	} {
		if made, err := fi.Commit(t.Context(), c); made || err == nil {
			t.Errorf("Commit(%s) = %v, %v; want it refused", c.Message, made, err)
		}
	}
	// Nothing a refused commit applied is left behind.
	for _, c := range []ReplayCommit{
		{Message: "same", Writes: []FileWrite{write("f.json", "hi"), write("dir/a.json", "{}\n")}},
		{Message: "gone", Removed: []string{"new.json"}},
	} {
		if made, err := fi.Commit(t.Context(), c); made || err != nil {
			t.Errorf("Commit(%s) = %v, %v; want no commit", c.Message, made, err)
		}
	}
	if n := fastImportCalls(f); n != 0 {
		t.Errorf("fast-import started for refused commits")
	}
	// A file becomes a directory once it is removed in an earlier commit,
	// and a directory becomes a file within one commit.
	for _, c := range []ReplayCommit{
		{Message: "remove", Removed: []string{"f.json"}},
		{Message: "to dir", Writes: []FileWrite{write("f.json/x", "x")}},
		{Message: "to file", Removed: []string{"f.json/x"}, Writes: []FileWrite{write("f.json", "hi")}},
	} {
		if made, err := fi.Commit(t.Context(), c); !made || err != nil {
			t.Errorf("Commit(%s) = %v, %v; want a commit", c.Message, made, err)
		}
	}
}

// git commit --only fails on a commit that removes a file of the tip and
// writes below it, as it tries to add the new directory at the file's path,
// so the fast-import writer refuses that commit too.
func TestFastImportRefusesFileTurnedDirectoryInOneCommit(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	writeFile(t, filepath.Join(dir, "x"), "file\n")
	gitEnv(t, dir, nil, "add", "x")
	gitEnv(t, dir, nil, "commit", "-q", "-m", "x")
	start := revOf(t, dir, "HEAD")
	flip := ReplayCommit{Message: "flip", Removed: []string{"x"}, Writes: []FileWrite{write("x/y.json", "y\n")}}

	ref := gitRepo(t)
	gitEnv(t, ref, nil, "fetch", "-q", dir, "HEAD")
	gitEnv(t, ref, nil, "reset", "-q", "--hard", "FETCH_HEAD")
	gitEnv(t, ref, nil, "rm", "-q", "x")
	writeFile(t, filepath.Join(ref, "x", "y.json"), "y\n")
	gitEnv(t, ref, nil, "add", "x/y.json")
	if _, err := realGit(t, ref, "", nil, "commit", "-q", "-m", "flip", "--only", "--", "x", "x/y.json"); err == nil {
		t.Fatal("git commit --only recorded a file turned into a directory; the refusal is no longer needed")
	}

	fi := New(run.Exec{}).FastImport(dir, start)
	if made, err := fi.Commit(t.Context(), flip); made || err == nil {
		t.Fatalf("Commit(flip) = %v, %v; want a refusal", made, err)
	}
	if err := fi.Abort(t.Context()); err != nil {
		t.Fatal(err)
	}
	if head := revOf(t, dir, "HEAD"); head != start {
		t.Errorf("HEAD moved to %s", head)
	}
	assertNoReplayLeft(t, dir)
}

// TestFastImportAuthorMatchesGitCommit compares the author line in the
// stream with the one git commit --author records.
func TestFastImportAuthorMatchesGitCommit(t *testing.T) {
	fastImportEnv(t)
	const date = "2026-03-29T03:30:00+02:00"
	authors := []string{"Dr. O'Neil, Jr. <x@y>", "  Ünïcødé  <u@x>", "A <b <c@d>", "Name <e>", ""}
	dir, ref := gitRepo(t), gitRepo(t)
	r := &teeRunner{}
	fi := New(r).FastImport(dir, "")
	for i, author := range authors {
		c := ReplayCommit{Author: author, Date: date, Message: "m", Writes: []FileWrite{write(strconv.Itoa(i), "x")}}
		if made, err := fi.Commit(t.Context(), c); !made || err != nil {
			t.Fatalf("Commit by %q = %v, %v", author, made, err)
		}
	}
	if err := fi.Abort(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertNoReplayLeft(t, dir)
	got := regexp.MustCompile(`(?m)^author .*$`).FindAllString(r.input(), -1)
	if len(got) != len(authors) {
		t.Fatalf("stream has %d author lines, want %d:\n%s", len(got), len(authors), r.input())
	}
	for i, author := range authors {
		args := []string{"commit", "-q", "--allow-empty", "--date=" + date, "--message=m"}
		if author != "" {
			args = append(args, "--author="+author)
		}
		gitOut(t, ref, args...)
		want := regexp.MustCompile(`(?m)^author .*$`).FindString(gitOut(t, ref, "cat-file", "commit", "HEAD"))
		if got[i] != want {
			t.Errorf("author %q: stream has %q, git commit records %q", author, got[i], want)
		}
		t.Logf("author %q\n  stream:     %s\n  git commit: %s", author, got[i], want)
	}
}

// TestFastImportReadsCommitConfig checks the cleanup, comment and file mode
// config of the export's repository reach the stream.
func TestFastImportReadsCommitConfig(t *testing.T) {
	fastImportEnv(t)
	dir := gitRepo(t)
	for _, kv := range [][2]string{{"commit.cleanup", "strip"}, {"core.commentChar", ";"}, {"core.fileMode", "false"}} {
		gitOut(t, dir, "config", kv[0], kv[1])
	}
	gitOut(t, dir, "commit", "-q", "--allow-empty", "--message=root")
	start := strings.TrimSpace(gitOut(t, dir, "rev-parse", "HEAD"))
	r := &teeRunner{}
	fi := New(r).FastImport(dir, start)
	c := ReplayCommit{Message: "; dropped\n# kept  \n", Writes: []FileWrite{write("a.json", "{}")}}
	if made, err := fi.Commit(t.Context(), c); !made || err != nil {
		t.Fatalf("Commit = %v, %v", made, err)
	}
	if err := fi.Abort(t.Context()); err != nil {
		t.Fatal(err)
	}
	if want := "data 7\n# kept\n"; !strings.Contains(r.input(), want) {
		t.Errorf("stream lacks %q:\n%s", want, r.input())
	}
	assertNoReplayLeft(t, dir)
}

func TestPickCommentMatchesGit(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t)
	for _, msg := range []string{"subject\n", "#a\nb #c\n", "#a\n;b\n@c\nd\n", "x\r#y\n;z\n"} {
		comment, err := pickComment(msg)
		if err != nil {
			t.Fatal(err)
		}
		got, err := cleanMessage(msg, "strip", comment)
		gitOut(t, dir, "-c", "core.commentChar=auto", "commit", "-q", "--allow-empty", "--cleanup=strip", "--message="+msg)
		_, want, _ := strings.Cut(gitOut(t, dir, "cat-file", "commit", "HEAD"), "\n\n")
		if err != nil || got != want {
			t.Errorf("%q: comment %q cleans to %q, %v; git commit records %q", msg, comment, got, err, want)
		}
	}
	if _, err := pickComment("#\n;\n@\n!\n$\n%\n^\n&\n|\n:\n"); err == nil {
		t.Error("pickComment found a comment character when every one starts a line")
	}
}

// TestFastImportSequence pins the git calls and the stream of a two-commit
// replay in a subdirectory, under core.fileMode=false.
func TestFastImportSequence(t *testing.T) {
	t.Parallel()
	f := &run.Fake{}
	f.Register(`^git rev-parse --show-prefix$`, "sub/\n", 0)
	f.Register(`^git config `, "core.filemode\nfalse\x00", 0)
	f.Register(`^git var GIT_COMMITTER_IDENT$`, "C <c@x> 1600000000 -0230\n", 0)
	f.Register(`^git ls-tree `, "100644 blob aaaa\ta.json\x00100755 blob bbbb\tx.sh\x00160000 commit cccc\tmod\x00", 0)
	f.Register(`^git cat-file --batch$`, "aaaa blob 3\n{}\n\nbbbb blob 2\nhi\n", 0)
	f.Register(`^git var GIT_AUTHOR_IDENT$`, "A <a@x> 1700000000 +0100\n", 0)
	f.Register(`^git fast-import `, "", 0)
	f.Register(`^git update-ref -d `, "", 0)
	fi := New(f).FastImport("/repo/sub", testStart)
	for _, c := range []ReplayCommit{
		{
			Author: "Jane <jane@x>", Date: "2026-06-01T12:00:00+05:45", Message: "Add b  \n\n",
			Writes: []FileWrite{write("b c.json", "{}\n"), write("x.sh", "ho")},
		},
		{Message: "Drop a", Removed: []string{"a.json"}},
	} {
		if made, err := fi.Commit(t.Context(), c); !made || err != nil {
			t.Fatalf("Commit(%s) = %v, %v", c.Message, made, err)
		}
	}
	if err := fi.Abort(t.Context()); err != nil {
		t.Fatal(err)
	}
	ref := "refs/weg/replay/" + strconv.Itoa(os.Getpid())
	want := []string{
		"rev-parse --show-prefix",
		"config -z --get-regexp " + commitConfig,
		"var GIT_COMMITTER_IDENT",
		"ls-tree -r -z " + testStart,
		"cat-file --batch",
		"var GIT_AUTHOR_IDENT",
		"fast-import --done --quiet --force --date-format=raw",
		"var GIT_AUTHOR_IDENT",
		"update-ref -d " + ref,
	}
	calls := f.Calls()
	var got []string
	for _, c := range calls {
		got = append(got, strings.Join(c.Args, " "))
		if c.Name != "git" || c.Dir != "/repo/sub" {
			t.Errorf("call %q ran %s in %s", got[len(got)-1], c.Name, c.Dir)
		}
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	const authorEnv = "\nGIT_AUTHOR_NAME=Jane\nGIT_AUTHOR_EMAIL=jane@x"
	if env := calls[5].Env; !strings.HasSuffix(strings.Join(env, "\n"), authorEnv) {
		t.Errorf("author git var env ends %q", env[len(env)-2:])
	}
	stream := "reset " + ref + "\nfrom " + testStart + "\n\n" +
		"commit " + ref + "\nauthor A <a@x> 1780294500 +0545\ncommitter C <c@x> 1780294500 +0545\n" +
		"data 6\nAdd b\n" +
		"M 100644 inline \"sub/b c.json\"\ndata 3\n{}\n\n" +
		"M 100755 inline \"sub/x.sh\"\ndata 2\nho\n\n" +
		"commit " + ref + "\nauthor A <a@x> 1700000000 +0100\ncommitter C <c@x> 1600000000 -0230\n" +
		"data 7\nDrop a\nD \"sub/a.json\"\n\n" +
		"done\n"
	if got := string(f.StreamInput(6)); got != stream {
		t.Errorf("stream:\n%q\nwant:\n%q", got, stream)
	}
}
