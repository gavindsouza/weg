/*
Copyright © 2025 Gavin <me@gavv.in>

Both replay writers, fed the same commits on two copies of one starting
repository, must leave the same export: the same tip, index, status and
working tree.
*/
package pull

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/run"
)

// startSetup builds a scenario's starting repository under root and returns
// the export dir in it and the start commit ("" for an unborn branch).
type startSetup func(t *testing.T, root string) (dir, start string)

// dualWriters builds the start under a temp root, copies it, records
// commits with the per-commit writer on one copy and the fast-import writer
// on the other, fails the test unless both made the same commits and left
// the same export, and checks the tip against its pin. When a commit fails
// in both, the per-commit writer's partial replay is left to the engine's
// restore, so only the fast-import copy must still be at the start.
func dualWriters(t *testing.T, setup startSetup, commits []gitx.ReplayCommit) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_DATE", fixedGitDate)
	t.Setenv("GIT_COMMITTER_DATE", fixedGitDate)
	rootA := t.TempDir()
	dirA, start := setup(t, rootA)
	rel, err := filepath.Rel(rootA, dirA)
	if err != nil {
		t.Fatal(err)
	}
	rootB := copyTree(t, rootA)
	before := exportState(t, rootA)
	ctx := t.Context()
	old := &commitWriter{git: gitx.New(run.Exec{}), dir: dirA, touched: map[string]bool{}}
	fast := newTestEngine(t).git.FastImport(filepath.Join(rootB, rel), start)
	writers := []replayWriter{old, fast}
	for i, c := range commits {
		madeA, errA := old.Commit(ctx, c)
		madeB, errB := fast.Commit(ctx, c)
		if madeA != madeB || (errA == nil) != (errB == nil) {
			t.Fatalf("commit %d: per-commit made %v, %v; fast-import made %v, %v", i, madeA, errA, madeB, errB)
		}
		if errA != nil {
			t.Logf("commit %d failed in both writers: %v; %v", i, errA, errB)
			abortAll(ctx, t, writers)
			requireSameState(t, before, exportState(t, rootB))
			tip := gitRun(t, rootB, "rev-parse", "HEAD")
			t.Logf("the fast-import writer left the export as it started, at %s", tip)
			checkPinnedTip(t, tip)
			return tip
		}
	}
	if _, errA := old.Finish(ctx); errA != nil {
		t.Fatalf("per-commit Finish: %v", errA)
	}
	touched, err := fast.Finish(ctx)
	if err != nil {
		t.Fatalf("fast-import Finish: %v", err)
	}
	if want := slices.Sorted(maps.Keys(old.touched)); !slices.Equal(touched, want) {
		t.Errorf("fast-import touched %q, per-commit touched %q", touched, want)
	}
	stateA, stateB := exportState(t, rootA), exportState(t, rootB)
	requireSameState(t, stateA, stateB)
	tip := gitRun(t, rootA, "rev-parse", "HEAD")
	t.Logf("both writers: tip %s; HEAD, refs, ls-files -s, status and working tree identical", tip)
	checkPinnedTip(t, tip)
	return tip
}

func abortAll(ctx context.Context, t *testing.T, writers []replayWriter) {
	t.Helper()
	for _, w := range writers {
		if err := w.Abort(ctx); err != nil {
			t.Fatalf("Abort: %v", err)
		}
	}
}

// initRepo makes root a repository on main with the replay's identity and
// the given config key and value pairs.
func initRepo(t *testing.T, root string, config ...string) {
	t.Helper()
	gitRun(t, root, "init", "-q", "-b", "main")
	config = append([]string{
		"user.name", "weg-sync[bot]", "user.email", "bot@example.com",
		"commit.gpgsign", "false",
	}, config...)
	for i := 0; i+1 < len(config); i += 2 {
		gitRun(t, root, "config", config[i], config[i+1])
	}
}

// put writes data to the slash path p under root.
func put(t *testing.T, root, p, data string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(p))
	mkdirAll(t, filepath.Dir(full))
	writeFile(t, full, []byte(data))
}

// commitAll commits everything in root and returns the new HEAD.
func commitAll(t *testing.T, root, msg string) string {
	t.Helper()
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "commit", "-q", "--no-verify", "-m", msg)
	return gitRun(t, root, "rev-parse", "HEAD")
}

// startWith is a start whose one commit holds files, given as path and
// content pairs, with config set in the repository.
func startWith(config []string, files ...string) startSetup {
	return func(t *testing.T, root string) (string, string) {
		t.Helper()
		initRepo(t, root, config...)
		for i := 0; i+1 < len(files); i += 2 {
			put(t, root, files[i], files[i+1])
		}
		return root, commitAll(t, root, "start")
	}
}

func unborn(t *testing.T, root string) (string, string) {
	t.Helper()
	initRepo(t, root)
	put(t, root, ".weg/site.toml", "untracked\n")
	return root, ""
}

const (
	dualAuthor = "Ann Example <ann@example.com>"
	dualDate   = "2026-10-02T10:00:00+02:00"
)

// wr is a replayed write of a plain file.
func wr(p, data string) gitx.FileWrite {
	return gitx.FileWrite{Path: p, Mode: gitx.ModeFile, Data: []byte(data)}
}

// rc is a replayed commit with the scenario author and date.
func rc(msg string, removed []string, writes ...gitx.FileWrite) gitx.ReplayCommit {
	return gitx.ReplayCommit{
		Author: dualAuthor, Date: dualDate, Message: msg, Removed: removed, Writes: writes,
		Label: msg,
	}
}

func TestReplayWritersDual(t *testing.T) {
	awkward := []string{
		"with space.json", `quote"d.json`, `back\slash.json`, "tab\tname.json",
		"ü/naïve.json", "-rf.json", "sales_[old].json", "*.json",
	}
	var awkwardWrites []gitx.FileWrite
	for _, p := range awkward {
		awkwardWrites = append(awkwardWrites, wr(p, p+"\n"))
	}
	messages := []string{
		"trailing spaces   \n", "no final newline", "\n\nleading and trailing blanks\n\n\n",
		"runs\n\n\n\nof blanks\n", "subject\n# a hash line\nbody\n", "crlf subject\r\n\r\nbody\r\n",
		"; a semicolon line\nGrüße aus Köln\n",
	}
	var messageCommits []gitx.ReplayCommit
	for i, m := range messages {
		messageCommits = append(messageCommits, rc(m, nil, wr("msg.json", string(rune('a'+i)))))
	}
	tests := []struct {
		name    string
		setup   startSetup
		commits []gitx.ReplayCommit
	}{
		{"rename", startWith(nil, "old_mod/x/a.json", "a\n", "keep.json", "k\n"), []gitx.ReplayCommit{
			rc("move a", []string{"old_mod/x/a.json"}, wr("new_mod/x/a.json", "a\n")),
		}},
		{"delete", startWith(nil, "a.json", "a\n", "b.json", "b\n"), []gitx.ReplayCommit{
			rc("delete a", []string{"a.json"}),
		}},
		{"delete missing", startWith(nil, "a.json", "a\n"), []gitx.ReplayCommit{
			rc("delete nothing", []string{"missing.json"}),
		}},
		{"delete then re-add", startWith(nil, "a.json", "a\n", "b.json", "b\n"), []gitx.ReplayCommit{
			rc("delete a", []string{"a.json"}), rc("touch b", nil, wr("b.json", "b2\n")),
			rc("a is back", nil, wr("a.json", "a again\n")),
		}},
		{"file to directory and back", startWith(nil, "x", "file\n"), []gitx.ReplayCommit{
			rc("to dir", []string{"x"}, wr("x/y.json", "y\n")), rc("to file", []string{"x/y.json"}, wr("x", "file 2\n")),
		}},
		{"file to directory across commits", startWith(nil, "x", "file\n"), []gitx.ReplayCommit{
			rc("remove x", []string{"x"}), rc("to dir", nil, wr("x/y.json", "y\n")),
			rc("to file", []string{"x/y.json"}, wr("x", "file 2\n")),
		}},
		{"directory to file and back", startWith(nil, "x/y.json", "y\n"), []gitx.ReplayCommit{
			rc("to file", []string{"x/y.json"}, wr("x", "file\n")), rc("to dir", []string{"x"}, wr("x/y.json", "y 2\n")),
		}},
		{"modes", startModes(), modeCommits()},
		{"modes without filemode", startModes("core.filemode", "false"), modeCommits()},
		{"empty changes", startWith(nil, "a.json", "same\n"), []gitx.ReplayCommit{
			rc("same bytes", nil, wr("a.json", "same\n")), rc("nothing at all", nil),
			rc("real 1", nil, wr("b.json", "1\n")), rc("no-op", nil, wr("a.json", "same\n")),
			rc("real 2", nil, wr("b.json", "2\n")),
		}},
		{"awkward paths", unborn, []gitx.ReplayCommit{
			rc("awkward", nil, awkwardWrites...),
			rc("remove some", []string{"*.json", "-rf.json", "sales_[old].json"}, wr("ü/naïve.json", "again\n")),
		}},
		{"messages", startWith(nil, "msg.json", "-"), messageCommits},
		{"messages verbatim", startWith([]string{"commit.cleanup", "verbatim"}, "msg.json", "-"), messageCommits},
		{
			"messages strip", startWith([]string{"commit.cleanup", "strip", "core.commentChar", ";"}, "msg.json", "-"),
			messageCommits,
		},
		{"messages latin1", startWith([]string{"i18n.commitEncoding", "ISO-8859-1"}, "msg.json", "-"), messageCommits},
		{"dates", startWith(nil, "d.json", "-"), dateCommits(t)},
		{"authors", startWith(nil, "who.json", "-"), []gitx.ReplayCommit{
			{Message: "configured", Date: dualDate, Writes: []gitx.FileWrite{wr("who.json", "1")}},
			{Author: "Jürgen Groß <jürgen@exämple.de>", Message: "non-ascii", Writes: []gitx.FileWrite{wr("who.json", "2")}},
			{
				Author: ` ;"Bob, the 'Builder'"., <  bob@example.com.;>`, Message: "crud",
				Writes: []gitx.FileWrite{wr("who.json", "3")},
			},
		}},
		{"unborn", unborn, []gitx.ReplayCommit{
			rc("first", nil, wr("a/one.json", "1\n")), rc("second", []string{"a/one.json"}, wr("b/two.json", "2\n")),
		}},
		{"three commits deep", startDeep, []gitx.ReplayCommit{
			rc("on top", []string{"a.json"}, wr("c.json", "c\n")),
		}},
		{"subdirectory", startSubdir, []gitx.ReplayCommit{
			rc("inside", []string{"a.json"}, wr("b.json", "b\n")), rc("again", nil, wr("a.json", "a again\n")),
		}},
		{"detached head", startDetached, []gitx.ReplayCommit{
			rc("detached", nil, wr("a.json", "detached\n")),
		}},
		{"user state", startUserState, []gitx.ReplayCommit{
			rc("over an unstaged edit", nil, wr("edited.json", "replayed\n")),
			rc("untracked at a removed path", []string{"untracked_gone.json"}),
			rc("over an untracked file", nil, wr("untracked_new.json", "replayed\n")),
			rc("staged deletions", []string{"deleted_removed.json"}, wr("deleted_written.json", "back\n")),
			rc("same bytes as HEAD", nil, wr("deleted_same.json", "same\n")),
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { dualWriters(t, tt.setup, tt.commits) })
	}
}

// startModes is a start with an executable file and a symlink at paths the
// replay writes, with config set after the start commit.
func startModes(config ...string) startSetup {
	return func(t *testing.T, root string) (string, string) {
		t.Helper()
		initRepo(t, root)
		put(t, root, "target.json", "t\n")
		for p, data := range map[string]string{"exec.json": "x\n", "exec_same.json": "same\n"} {
			if err := os.WriteFile(filepath.Join(root, p), []byte(data), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink("target.json", filepath.Join(root, "link.json")); err != nil {
			t.Fatal(err)
		}
		start := commitAll(t, root, "start")
		for i := 0; i+1 < len(config); i += 2 {
			gitRun(t, root, "config", config[i], config[i+1])
		}
		return root, start
	}
}

func modeCommits() []gitx.ReplayCommit {
	return []gitx.ReplayCommit{
		rc("new bytes", nil, wr("exec.json", "y\n")),
		rc("same bytes", nil, wr("exec_same.json", "same\n")),
		rc("over a link", nil, wr("link.json", "not a link\n")),
	}
}

// dateCommits covers both 2026 DST edges in Berlin, offsets that are not
// whole hours, the far east of the date line, UTC and no date at all.
func dateCommits(t *testing.T) []gitx.ReplayCommit {
	t.Helper()
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	zone := func(name string, h, m int) *time.Location {
		sign := 1
		if h < 0 {
			sign = -1
		}
		return time.FixedZone(name, h*3600+sign*m*60)
	}
	times := []time.Time{
		time.Date(2026, 3, 29, 1, 59, 59, 0, berlin), time.Date(2026, 3, 29, 3, 0, 0, 0, berlin),
		time.Date(2026, 10, 25, 2, 30, 0, 0, berlin), time.Date(2026, 10, 25, 2, 30, 0, 0, berlin).Add(time.Hour),
		time.Date(2026, 5, 1, 9, 0, 0, 0, zone("NPT", 5, 45)), time.Date(2026, 5, 1, 9, 0, 0, 0, zone("NST", -3, 30)),
		time.Date(2026, 5, 1, 9, 0, 0, 0, zone("CHAST", 12, 45)), time.Date(2026, 5, 1, 9, 0, 0, 0, zone("LINT", 14, 0)),
		time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC),
		{},
	}
	commits := make([]gitx.ReplayCommit, len(times))
	for i, when := range times {
		date := formatGitDate(when)
		commits[i] = rc("dated "+date, nil, wr("d.json", date+"\n"))
		commits[i].Date = date
	}
	return commits
}

func startDeep(t *testing.T, root string) (string, string) {
	t.Helper()
	initRepo(t, root)
	put(t, root, "a.json", "1\n")
	commitAll(t, root, "one")
	put(t, root, "b.json", "2\n")
	commitAll(t, root, "two")
	put(t, root, "a.json", "3\n")
	return root, commitAll(t, root, "three")
}

func startSubdir(t *testing.T, root string) (string, string) {
	t.Helper()
	initRepo(t, root)
	put(t, root, "outside.json", "o\n")
	put(t, root, "a.json", "top-level a\n")
	put(t, root, "site/a.json", "a\n")
	start := commitAll(t, root, "start")
	put(t, root, "outside.json", "edited outside\n")
	put(t, root, "untracked_outside.json", "u\n")
	return filepath.Join(root, "site"), start
}

func startDetached(t *testing.T, root string) (string, string) {
	t.Helper()
	_, start := startDeep(t, root)
	gitRun(t, root, "checkout", "-q", "--detach", "HEAD")
	return root, start
}

// startUserState leaves the user's own work around the paths the replay
// touches: a staged new file elsewhere, an unstaged edit, untracked files
// at a removed and a written path, an ignored file and staged deletions.
func startUserState(t *testing.T, root string) (string, string) {
	t.Helper()
	initRepo(t, root)
	for _, p := range []string{"edited.json", "deleted_removed.json", "deleted_written.json"} {
		put(t, root, p, p+"\n")
	}
	put(t, root, "deleted_same.json", "same\n")
	put(t, root, ".gitignore", "*.log\n")
	start := commitAll(t, root, "start")
	put(t, root, "staged_elsewhere.json", "staged\n")
	gitRun(t, root, "add", "staged_elsewhere.json")
	put(t, root, "edited.json", "unstaged edit\n")
	put(t, root, "untracked_gone.json", "mine\n")
	put(t, root, "untracked_new.json", "mine\n")
	put(t, root, "debug.log", "ignored\n")
	gitRun(t, root, "rm", "-q", "deleted_removed.json", "deleted_written.json", "deleted_same.json")
	return root, start
}

// streamCounter counts the processes started with a stdin stream.
type streamCounter struct {
	run.Runner

	streams int
}

func (s *streamCounter) Stream(ctx context.Context, c run.Cmd) (run.Stream, error) {
	s.streams++
	return s.Runner.Stream(ctx, c)
}

// The per-commit writer accepted a path with a newline; a fast-import
// stream cannot carry one, so the fast-import writer refuses it before it
// starts fast-import, and the export is left as it was.
func TestWritersFastImportRefusesNewlinePath(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	_, start := startWith(nil, "a.json", "a\n")(t, root)
	before := exportState(t, root)
	counter := &streamCounter{Runner: run.Exec{}}
	fast := gitx.New(counter).FastImport(root, start)
	made, err := fast.Commit(t.Context(), rc("newline", nil, wr("a\nb.json", "x\n")))
	if made || err == nil {
		t.Fatalf("Commit = %v, %v; want a refusal", made, err)
	}
	if err := fast.Abort(t.Context()); err != nil {
		t.Fatal(err)
	}
	if counter.streams != 0 {
		t.Errorf("fast-import started %d times for a refused path", counter.streams)
	}
	requireSameState(t, before, exportState(t, root))
}
