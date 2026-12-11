package pull

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/remote/gitx"
	remote "github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/run"
)

// commitHeader starts every commit the fast-import writer streams. The
// writer flushes after each commit and a commit's header comes first in
// its flush, so a header never straddles two writes.
const commitHeader = "commit refs/weg/"

// commitStream passes writes on to a fast-import stream and calls at as
// the n-th commit header goes through; what at returns is sent just ahead
// of that header.
type commitStream struct {
	run.Stream
	seen int
	at   func(n int) string
}

func (s *commitStream) Write(p []byte) (int, error) {
	sent, from := 0, 0
	for {
		i := bytes.Index(p[from:], []byte(commitHeader))
		if i < 0 {
			break
		}
		i += from
		s.seen++
		if extra := s.at(s.seen); extra != "" {
			if n, err := s.Stream.Write(p[sent:i]); err != nil {
				return sent + n, err
			}
			if _, err := io.WriteString(s.Stream, extra); err != nil {
				return i, err
			}
			sent = i
		}
		from = i + len(commitHeader)
	}
	n, err := s.Stream.Write(p[sent:])
	return sent + n, err
}

// cancelAfterCommits runs real git and cancels the run's context as the
// n-th replayed commit goes into fast-import, the way a Ctrl-C between two
// replayed commits would: commit n still reaches fast-import whole, and the
// replay stops at the next commit boundary.
type cancelAfterCommits struct {
	run.Runner
	cancel context.CancelFunc
	n      int
	seen   int // commit headers streamed
}

func (c *cancelAfterCommits) Stream(ctx context.Context, cmd run.Cmd) (run.Stream, error) {
	s, err := c.Runner.Stream(ctx, cmd)
	if err != nil {
		return nil, err
	}
	return &commitStream{Stream: s, at: func(n int) string {
		c.seen = n
		if n == c.n {
			c.cancel()
		}
		return ""
	}}, nil
}

// corruptBeforeCommit runs real git and sends a command fast-import does not
// know just ahead of the k-th replayed commit.
type corruptBeforeCommit struct {
	run.Runner
	k int
}

func (c corruptBeforeCommit) Stream(ctx context.Context, cmd run.Cmd) (run.Stream, error) {
	s, err := c.Runner.Stream(ctx, cmd)
	if err != nil {
		return nil, err
	}
	return &commitStream{Stream: s, at: func(n int) string {
		if n == c.k {
			return "bogus-command\n"
		}
		return ""
	}}, nil
}

// An interrupt between two replayed commits stops the replay at the commit
// boundary. The replayed commits only ever reached fast-import's scratch
// ref, so the export is still at the commit the pull started from: the
// branch, the index and the working tree were never changed, and the git
// commands that end the stream are not cancelled with the run, so no
// index lock is left behind.
func TestReplayInterruptKeepsTheStartCommit(t *testing.T) {
	site := newFakeHistorySite(t)
	calc := map[string]any{"doctype": "Server Script", "name": "Calc", "script": "x = 1"}
	calcPath := "projects/server_script/calc.json"
	repo := newHistoryRepo(t, site, time.Date(2026, 10, 20, 5, 0, 0, 0, time.UTC),
		[]remote.Entity{{Type: remote.EntityServerScript, Name: "Calc", Module: "Projects", Data: calc, FilePath: calcPath}})
	startHead := gitRun(t, repo.dir, "rev-parse", "HEAD")
	statusBefore := gitRun(t, repo.dir, "status", "--porcelain")

	fresh := map[string]any{
		"doctype": "Server Script", "name": "Fresh", "script": "y = 1",
		"owner": "b@example.com", "creation": "2026-10-20 10:00:00.000000",
	}
	now := []remote.Entity{
		{
			Type: remote.EntityServerScript, Name: "Calc", Module: "Projects", Data: copyDoc(calc, "script", "x = 2"),
			FilePath: calcPath,
		},
		{
			Type: remote.EntityServerScript, Name: "Fresh", Module: "Projects", Data: fresh,
			FilePath: "projects/server_script/fresh.json",
		},
	}
	site.versions = []remote.VersionRecord{{
		Name: "v1", RefDoctype: "Server Script", Docname: "Calc",
		Owner: "a@example.com", Creation: "2026-10-20 09:00:00.000000", Data: `{"changed":[["script","x = 1","x = 2"]]}`,
	}}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	runner := &cancelAfterCommits{Runner: run.Exec{}, cancel: cancel, n: 1}
	repo.eng.git = gitx.New(runner)

	err := repo.pullContext(ctx, time.Date(2026, 10, 21, 5, 0, 0, 0, time.UTC), &remote.FetchResult{Entities: now})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("pull error = %v, want context.Canceled", err)
	}
	if runner.seen == 0 {
		t.Fatal("no replayed commit was made before the interrupt")
	}
	if head := gitRun(t, repo.dir, "rev-parse", "HEAD"); head != startHead {
		t.Errorf("HEAD = %s, want the start commit %s", head, startHead)
	}
	if status := gitRun(t, repo.dir, "status", "--porcelain"); status != statusBefore {
		t.Errorf("status after the interrupt:\n%s\nwant:\n%s", status, statusBefore)
	}
	if _, err := os.Stat(filepath.Join(repo.root, ".git", "index.lock")); !os.IsNotExist(err) {
		t.Errorf(".git/index.lock left behind (stat err %v)", err)
	}
}

// addLocalWork leaves the user's own work in the reconstruct fixture's
// export: an unstaged edit to a file the replay rewrites, an untracked
// file, an ignored file and a staged new file.
func addLocalWork(t *testing.T, fx *reconstructFixture) {
	t.Helper()
	dir := fx.repo.dir
	writeFile(t, filepath.Join(dir, fx.scriptPath), []byte("local edit\n"))
	writeFile(t, filepath.Join(dir, "untracked.txt"), []byte("mine\n"))
	writeFile(t, filepath.Join(fx.repo.root, ".git", "info", "exclude"), []byte("*.log\n"))
	writeFile(t, filepath.Join(dir, "debug.log"), []byte("ignored\n"))
	writeFile(t, filepath.Join(dir, "staged.txt"), []byte("staged\n"))
	gitRun(t, dir, "add", "staged.txt")
}

// requireNoReplayLeft fails the test when a scratch ref or an index lock is
// left in the repository at root. A crash report is checked only when
// fast-import is expected to have exited cleanly.
func requireNoReplayLeft(t *testing.T, root string, crashAllowed bool) {
	t.Helper()
	if refs := gitRun(t, root, "for-each-ref", "refs/weg"); refs != "" {
		t.Errorf("refs left under refs/weg:\n%s", refs)
	}
	if _, err := os.Stat(filepath.Join(root, ".git", "index.lock")); !os.IsNotExist(err) {
		t.Errorf(".git/index.lock left behind (stat err %v)", err)
	}
	if crashes, _ := filepath.Glob(filepath.Join(root, ".git", "fast_import_crash_*")); !crashAllowed && len(crashes) > 0 {
		t.Errorf("fast-import left crash reports: %v", crashes)
	}
}

// An interrupt after any number of the fixture's five replayed commits
// leaves the branch, the index, the working tree and the user's own work
// exactly as they were, and a rerun then reaches the pinned tip, the one a
// pull of the same export that was never interrupted reaches. The rerun
// runs once the unstaged edit of a file the pull changes is undone.
func TestReplayInterruptAfterEachCommit(t *testing.T) {
	for n := 1; n <= 4; n++ {
		t.Run("n="+strconv.Itoa(n), func(t *testing.T) {
			fx := newReconstructFixture(t)
			repo := fx.repo
			addLocalWork(t, fx)
			before := exportState(t, repo.root)

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			runner := &cancelAfterCommits{Runner: run.Exec{}, cancel: cancel, n: n}
			repo.eng.git = gitx.New(runner)
			err := repo.pullContext(ctx, fx.until, &remote.FetchResult{Entities: fx.current})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("pull error = %v, want context.Canceled", err)
			}
			if runner.seen != n {
				t.Fatalf("%d commits streamed before the replay stopped, want %d", runner.seen, n)
			}
			requireSameState(t, before, exportState(t, repo.root))
			requireNoReplayLeft(t, repo.root, false)
			t.Logf("interrupted after %d of 5 commits: branch, index and working tree unchanged", n)

			// The unstaged edit is to a file the pull changes, which a pull
			// now refuses to overwrite; the rest of the local work stays.
			gitRun(t, repo.dir, "checkout", "--", fx.scriptPath)
			repo.eng.git = gitx.New(run.Exec{})
			if err := repo.pull(fx.until, fx.current); err != nil {
				t.Fatalf("rerun: %v", err)
			}
		})
	}
}

// A stream fast-import rejects fails the pull with fast-import's complaint
// and leaves the export as it was, whether the bad command comes before
// the first replayed commit or after some were streamed. fast-import dies
// on the bad command on purpose here, so the crash report it writes is
// allowed.
func TestReplayMalformedStreamLeavesExportUnchanged(t *testing.T) {
	for _, k := range []int{1, 3} {
		t.Run("k="+strconv.Itoa(k), func(t *testing.T) {
			fx := newReconstructFixture(t)
			repo := fx.repo
			addLocalWork(t, fx)
			before := exportState(t, repo.root)

			repo.eng.git = gitx.New(corruptBeforeCommit{Runner: run.Exec{}, k: k})
			err := repo.pullContext(t.Context(), fx.until, &remote.FetchResult{Entities: fx.current})
			if err == nil || !strings.Contains(err.Error(), "fast-import") ||
				!strings.Contains(err.Error(), "commits; none were kept") {
				t.Fatalf("pull error = %v, want a fast-import failure that says no streamed commit was kept", err)
			}
			t.Logf("pull: %v", err)
			requireSameState(t, before, exportState(t, repo.root))
			requireNoReplayLeft(t, repo.root, true)
		})
	}
}
