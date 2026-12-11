package env

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/run"
)

// upstreamBench is a satisfied bench whose frappe and erpnext are clones of
// upstream repositories under <tmp>/up, shallow unless deep is set. It
// returns the bench and the upstream directory of erpnext.
func upstreamBench(t *testing.T, deep bool) (Bench, string) {
	t.Helper()
	b, tmp := newBench(t, benchToml)
	recorded := satisfy(t, b, tmp)
	if err := state.Update(b.Project.Root, func(st *state.State) error { *st = *recorded; return nil }); err != nil {
		t.Fatal(err)
	}
	for _, app := range []string{"frappe", "erpnext"} {
		up := filepath.Join(tmp, "up", app)
		git(t, tmp, "clone", "-q", b.appDir(app), up)
		if err := os.RemoveAll(b.appDir(app)); err != nil {
			t.Fatal(err)
		}
		args := []string{"clone", "-q", "--branch", "version-15", "--single-branch"}
		if !deep {
			args = append(args, "--depth", "1")
		}
		git(t, tmp, append(args, "file://"+up, b.appDir(app))...)
	}
	return b, filepath.Join(tmp, "up", "erpnext")
}

// commitFile commits one new file in the repository at dir and returns the
// commit.
func commitFile(t *testing.T, dir, name string) string {
	t.Helper()
	writeFile(t, filepath.Join(dir, name), name+"\n")
	git(t, dir, "add", name)
	git(t, dir, "commit", "-q", "-m", name)
	return git(t, dir, "rev-parse", "HEAD")
}

func computeUpdate(t *testing.T, b Bench) Plan {
	t.Helper()
	st, err := state.Load(b.Project.Root)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := ComputeUpdate(context.Background(), &isolatedGit{Runner: run.Exec{}}, b, st)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestUpdatePlansNothingWhenUpstreamIsUnchanged(t *testing.T) {
	b, _ := upstreamBench(t, false)
	if plan := computeUpdate(t, b); !plan.Empty() {
		t.Errorf("steps = %q, want none", kinds(plan))
	}
}

func TestUpdateMovesAnAppToItsNewUpstreamCommit(t *testing.T) {
	b, up := upstreamBench(t, false)
	next := commitFile(t, up, "new.py")

	plan := computeUpdate(t, b)
	want := []string{
		"update-app:erpnext", "python-install:erpnext", "node-install:erpnext", "build",
		"start-db", "migrate:one.localhost", "migrate:two.localhost",
	}
	if got := kinds(plan); !slices.Equal(got, want) {
		t.Fatalf("steps = %q, want %q", got, want)
	}

	g := &isolatedGit{Runner: run.Exec{}}
	only := Plan{Steps: plan.Steps[:1]}
	if err := Apply(context.Background(), g, b, only, applyOpts(t, &bytes.Buffer{})); err != nil {
		t.Fatal(err)
	}
	if head := git(t, b.appDir("erpnext"), "rev-parse", "HEAD"); head != next {
		t.Errorf("apps/erpnext is at %s, want %s", head, next)
	}
	// The fetch is shallow, so the fast-forward has no merge base and the
	// update falls back to a reset that keeps the working tree.
	if !slices.ContainsFunc(g.calls, func(c []string) bool { return slices.Contains(c, "reset") }) {
		t.Errorf("no reset --keep among %q", g.calls)
	}

	// The code moved, so the reinstalls and the build follow, but no
	// further update.
	again := computeUpdate(t, b)
	if got := kinds(again); slices.Contains(got, "update-app:erpnext") || !slices.Contains(got, "python-install:erpnext") {
		t.Errorf("steps after the update = %q", got)
	}
}

func TestUpdateRefusesToDropLocalCommits(t *testing.T) {
	b, up := upstreamBench(t, true)
	local := commitFile(t, b.appDir("erpnext"), "local.py")
	commitFile(t, up, "new.py")

	plan := computeUpdate(t, b)
	if len(plan.Steps) == 0 || plan.Steps[0].ID != "update-app:erpnext" {
		t.Fatalf("steps = %q, want update-app:erpnext first", kinds(plan))
	}
	g := &isolatedGit{Runner: run.Exec{}}
	err := Apply(context.Background(), g, b, Plan{Steps: plan.Steps[:1]}, applyOpts(t, &bytes.Buffer{}))
	if errs.ExitCode(err) != errs.ExitRefused {
		t.Fatalf("Apply = %v, want a refusal", err)
	}
	if head := git(t, b.appDir("erpnext"), "rev-parse", "HEAD"); head != local {
		t.Errorf("apps/erpnext moved to %s, want it left at the local commit %s", head, local)
	}
}

func TestUpdateRefusesADirtyCheckout(t *testing.T) {
	b, up := upstreamBench(t, false)
	commitFile(t, up, "new.py")
	writeFile(t, filepath.Join(b.appDir("erpnext"), "README"), "edited\n")
	plan := computeUpdate(t, b)
	g := &isolatedGit{Runner: run.Exec{}}
	err := Apply(context.Background(), g, b, Plan{Steps: plan.Steps[:1]}, applyOpts(t, &bytes.Buffer{}))
	if errs.ExitCode(err) != errs.ExitRefused {
		t.Fatalf("Apply = %v, want a refusal", err)
	}
	if data, _ := os.ReadFile(filepath.Join(b.appDir("erpnext"), "README")); string(data) != "edited\n" {
		t.Errorf("README = %q, want the edit kept", data)
	}
}
