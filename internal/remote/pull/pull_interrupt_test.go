package pull

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/remote/gitx"
	remote "github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/run"
)

// cancelAfterCommit runs real git and cancels the run's context right after
// the first git commit succeeds, the way a Ctrl-C between two replayed
// commits would.
type cancelAfterCommit struct {
	run.Runner
	cancel  context.CancelFunc
	commits int
}

func (c *cancelAfterCommit) Run(ctx context.Context, cmd run.Cmd) error {
	err := c.Runner.Run(ctx, cmd)
	if err == nil && len(cmd.Args) > 0 && cmd.Args[0] == "commit" {
		c.commits++
		if c.commits == 1 {
			c.cancel()
		}
	}
	return err
}

// An interrupt between two replayed commits stops the replay at the commit
// boundary and rolls the export back to the commit the pull started from:
// the git commands of the rollback are not cancelled with the run, so none
// is killed midway and no index lock is left behind.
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
	runner := &cancelAfterCommit{Runner: run.Exec{}, cancel: cancel}
	repo.eng.git = gitx.New(runner)

	err := repo.pullContext(ctx, time.Date(2026, 10, 21, 5, 0, 0, 0, time.UTC), &remote.FetchResult{Entities: now})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("pull error = %v, want context.Canceled", err)
	}
	if runner.commits == 0 {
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
