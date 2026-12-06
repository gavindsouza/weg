package pull

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

// calcScript is a Server Script as the site holds it.
func calcScript(script string) map[string]any {
	return map[string]any{
		"doctype": "Server Script", "name": "Calc", "module": "Projects",
		"script_type": "API", "api_method": "calc", "script": script,
		"owner": "carol@example.com", "creation": "2025-03-01 08:00:00.000000",
		"modified": "2025-03-01 08:00:00.000000",
	}
}

// A pull whose window replays no commit would make only the reconcile
// commit. An interrupt before it leaves the export exactly as it was and
// exits 130, so a rerun replays the window.
func TestPullInterruptedWithNoReplayedCommitsChangesNothing(t *testing.T) {
	sc := newScenario(t)
	sc.site.docs["Server Script/Calc"] = calcScript("x = 1")
	if err := sc.clone(CloneOptions{}); err != nil {
		t.Fatalf("clone: %v", err)
	}
	// The script changes without a Version, so nothing is replayed.
	sc.site.docs["Server Script/Calc"] = calcScript("x = 2")
	before := sc.snapshot()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events := &cancelOnStep{text: "Reconstructing history...", cancel: cancel}
	sc.t.Chdir(sc.dir)
	headBefore := gitRun(t, sc.dir, "rev-parse", "HEAD")
	_, err := Pull(ctx, PullOptions{Events: events, Runner: run.Exec{}})
	if head := gitRun(t, sc.dir, "rev-parse", "HEAD"); head != headBefore {
		t.Errorf("HEAD moved from %s to %s: the reconcile commit was made after the interrupt", headBefore, head)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("pull error = %v, want context.Canceled", err)
	}
	if got := errs.ExitCode(err); got != errs.ExitInterrupted {
		t.Errorf("exit = %d, want %d (%v)", got, errs.ExitInterrupted, err)
	}
	requireSameState(t, before, sc.snapshot())
	requireNoReplayLeft(t, sc.dir, false)

	rerun := &recorder{}
	if _, err = sc.pull(PullOptions{Events: rerun}); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	if !rerun.has(EventStep, "Connected") {
		t.Errorf("the rerun did not reach the site: %v", rerun.events)
	}
	got, err := os.ReadFile(filepath.Join(sc.dir, "projects", "server_script", "calc.json"))
	if err != nil || !strings.Contains(string(got), "x = 2") {
		t.Errorf("the rerun did not bring the change in: %v\n%s", err, got)
	}
}

// A clone interrupted at the same point leaves an unborn branch, and a
// rerun completes: the version cache is kept.
func TestCloneInterruptedBeforeTheReconcileCommitLeavesAnUnbornBranch(t *testing.T) {
	sc := newScenario(t)
	sc.site.docs["Server Script/Calc"] = calcScript("x = 1")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events := &cancelOnStep{text: "Reconstructing history...", cancel: cancel}
	err := Clone(ctx, []string{sc.site.srv.URL, sc.dir}, CloneOptions{
		APIKey: "key", APISecret: "secret", NonInteractive: true,
		Exclude: cloneExcludes, Events: events, Runner: run.Exec{},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("clone error = %v, want context.Canceled", err)
	}
	if got := errs.ExitCode(err); got != errs.ExitInterrupted {
		t.Errorf("exit = %d, want %d (%v)", got, errs.ExitInterrupted, err)
	}
	if out := gitRun(t, sc.dir, "rev-list", "--all", "--count"); out != "0" {
		t.Errorf("%s commits after the interrupt, want an unborn branch", out)
	}

	rerun := &recorder{}
	if err := sc.clone(CloneOptions{Events: rerun}); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	if !rerun.has(EventStep, "Connected") {
		t.Errorf("the rerun did not reach the site: %v", rerun.events)
	}
	if !slices.ContainsFunc(sc.site.requests(), func(r string) bool {
		return strings.HasPrefix(r, "GET /api/resource/Server Script?")
	}) {
		t.Errorf("the site was never asked for its Server Scripts: %q", sc.site.requests())
	}
	if out := gitRun(t, sc.dir, "rev-parse", "--verify", "HEAD"); out == "" {
		t.Error("the rerun left no commit")
	}
}
