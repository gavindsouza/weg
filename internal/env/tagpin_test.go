package env

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

// The tags of tagBench's erpnext upstream: an annotated tag on its first
// commit and a lightweight one on its second, where version-15 ends.
const (
	annotatedTag   = "v15.1.0"
	lightweightTag = "v15.2.0"
)

// tagBench is a satisfied bench whose weg.toml pins erpnext to pin, a
// branch or a tag. erpnext is cloned from an upstream under <tmp>/up as
// checkout leaves it, and the state records its packages and assets at
// that commit. It returns the bench and the upstream.
func tagBench(t *testing.T, pin string, checkout func(t *testing.T, up, dir string)) (Bench, string) {
	t.Helper()
	b, tmp := newBench(t, strings.Replace(benchToml, `branch = "version-15"`, `branch = "`+pin+`"`, 1))
	recorded := satisfy(t, b, tmp)
	// frappe gets an upstream too, so update can fetch it.
	frappeUp := filepath.Join(tmp, "up", "frappe")
	git(t, tmp, "clone", "-q", b.appDir("frappe"), frappeUp)
	if err := os.RemoveAll(b.appDir("frappe")); err != nil {
		t.Fatal(err)
	}
	cloneAt("version-15")(t, "file://"+frappeUp, b.appDir("frappe"))
	up := filepath.Join(tmp, "up", "erpnext")
	git(t, tmp, "clone", "-q", b.appDir("erpnext"), up)
	git(t, up, "tag", "-a", annotatedTag, "-m", annotatedTag)
	commitFile(t, up, "second.py")
	git(t, up, "tag", lightweightTag)
	if err := os.RemoveAll(b.appDir("erpnext")); err != nil {
		t.Fatal(err)
	}
	checkout(t, "file://"+up, b.appDir("erpnext"))
	head := git(t, b.appDir("erpnext"), "rev-parse", "HEAD")
	recorded.Env.Installed = copyMap(recorded.Env.Installed)
	recorded.Env.Built = copyMap(recorded.Env.Built)
	recorded.Env.Installed["erpnext"], recorded.Env.Built["erpnext"] = head, head
	saveState(t, b, recorded)
	return b, up
}

// cloneAt clones as fetch-app does: shallow, one branch or tag.
func cloneAt(ref string) func(t *testing.T, up, dir string) {
	return func(t *testing.T, up, dir string) {
		t.Helper()
		git(t, filepath.Dir(dir), "clone", "-q", "--depth", "1", "--branch", ref, "--single-branch", up, dir)
	}
}

// detachAt clones in full and detaches at ref by hand, as a bench made by
// other tools may be.
func detachAt(ref string) func(t *testing.T, up, dir string) {
	return func(t *testing.T, up, dir string) {
		t.Helper()
		git(t, filepath.Dir(dir), "clone", "-q", up, dir)
		git(t, dir, "switch", "-q", "--detach", ref)
	}
}

// tagCommit returns the commit tag points at in the repository at dir.
func tagCommit(t *testing.T, dir, tag string) string {
	t.Helper()
	return git(t, dir, "rev-parse", tag+"^{commit}")
}

// switchErpnext applies the plan's switch-app:erpnext step alone.
func switchErpnext(t *testing.T, b Bench, plan Plan) error {
	t.Helper()
	i := slices.IndexFunc(plan.Steps, func(s Step) bool { return s.ID == "switch-app:erpnext" })
	if i < 0 {
		t.Fatalf("steps = %q, want switch-app:erpnext", kinds(plan))
	}
	g := &isolatedGit{Runner: run.Exec{}}
	return Apply(context.Background(), g, b, Plan{Steps: plan.Steps[i : i+1]}, applyOpts(t, &bytes.Buffer{}))
}

// checkDetachedAt checks that erpnext is detached at tag's commit and has
// no local branch named after it.
func checkDetachedAt(t *testing.T, b Bench, up, tag string) {
	t.Helper()
	dir := b.appDir("erpnext")
	if head, want := git(t, dir, "rev-parse", "HEAD"), tagCommit(t, up, tag); head != want {
		t.Errorf("apps/erpnext is at %s, want %s at %s", head, tag, want)
	}
	if branch := git(t, dir, "branch", "--show-current"); branch != "" {
		t.Errorf("apps/erpnext is on branch %q, want a detached HEAD", branch)
	}
	if heads := git(t, dir, "for-each-ref", "refs/heads/"+tag); heads != "" {
		t.Errorf("a local branch is named after the tag: %s", heads)
	}
}

// noAppMove fails when the plan still switches or updates erpnext.
func noAppMove(t *testing.T, plan Plan) {
	t.Helper()
	for _, id := range kinds(plan) {
		if id == "switch-app:erpnext" || id == "update-app:erpnext" {
			t.Errorf("steps = %q, want erpnext left where it is", kinds(plan))
		}
	}
}

func TestTagPinIsSatisfiedAtItsTag(t *testing.T) {
	for name, checkout := range map[string]func(t *testing.T, up, dir string){
		"annotated":             cloneAt(annotatedTag),
		"lightweight":           cloneAt(lightweightTag),
		"annotated, detached":   detachAt(annotatedTag),
		"lightweight, detached": detachAt(lightweightTag),
	} {
		t.Run(name, func(t *testing.T) {
			tag := annotatedTag
			if strings.HasPrefix(name, "lightweight") {
				tag = lightweightTag
			}
			b, _ := tagBench(t, tag, checkout)
			if plan := compute(t, b, loadState(t, b.Dir)); !plan.Empty() {
				t.Errorf("a checkout at its tag planned %q", kinds(plan))
			}
		})
	}
}

func TestTagPinElsewhereSwitchesToTheTag(t *testing.T) {
	for name, tc := range map[string]struct {
		from string
		to   string
	}{
		"tag to tag":         {lightweightTag, annotatedTag},
		"tag to other tag":   {annotatedTag, lightweightTag},
		"branch to tag":      {"version-15", annotatedTag},
		"detached elsewhere": {"HEAD~1", lightweightTag},
	} {
		t.Run(name, func(t *testing.T) {
			checkout := cloneAt(tc.from)
			if tc.from == "HEAD~1" {
				checkout = detachAt(tc.from)
			}
			b, up := tagBench(t, tc.to, checkout)
			plan := compute(t, b, loadState(t, b.Dir))
			if err := switchErpnext(t, b, plan); err != nil {
				t.Fatal(err)
			}
			checkDetachedAt(t, b, up, tc.to)
			noAppMove(t, compute(t, b, loadState(t, b.Dir)))
		})
	}
}

func TestTagPinMovesToABranchPin(t *testing.T) {
	b, up := tagBench(t, "version-15", cloneAt(annotatedTag))
	plan := compute(t, b, loadState(t, b.Dir))
	if err := switchErpnext(t, b, plan); err != nil {
		t.Fatal(err)
	}
	dir := b.appDir("erpnext")
	if branch := git(t, dir, "symbolic-ref", "--short", "HEAD"); branch != "version-15" {
		t.Errorf("apps/erpnext is on %q, want version-15", branch)
	}
	if head, want := git(t, dir, "rev-parse", "HEAD"), git(t, up, "rev-parse", "version-15"); head != want {
		t.Errorf("apps/erpnext is at %s, want version-15 at %s", head, want)
	}
	noAppMove(t, compute(t, b, loadState(t, b.Dir)))
}

func TestTagSwitchRefusesADirtyCheckout(t *testing.T) {
	b, _ := tagBench(t, lightweightTag, cloneAt(annotatedTag))
	dir := b.appDir("erpnext")
	before := git(t, dir, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(dir, "README"), "edited\n")
	plan := compute(t, b, loadState(t, b.Dir))
	err := switchErpnext(t, b, plan)
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeUncommittedChanges {
		t.Fatalf("Apply = %v, want an uncommitted_changes refusal", err)
	}
	if head := git(t, dir, "rev-parse", "HEAD"); head != before {
		t.Errorf("apps/erpnext moved to %s, want it left at %s", head, before)
	}
}

func TestUpdateLeavesATagPinAlone(t *testing.T) {
	for _, tag := range []string{annotatedTag, lightweightTag} {
		t.Run(tag, func(t *testing.T) {
			b, up := tagBench(t, tag, cloneAt(tag))
			commitFile(t, up, "later.py")
			g := &isolatedGit{Runner: run.Exec{}}
			plan, err := ComputeUpdate(context.Background(), g, b, loadState(t, b.Dir))
			if err != nil {
				t.Fatal(err)
			}
			if !plan.Empty() {
				t.Errorf("update planned %q for a checkout at its tag", kinds(plan))
			}
			for _, c := range g.calls {
				if slices.Contains(c, "fetch") && slices.Contains(c, b.appDir("erpnext")) {
					t.Errorf("update fetched for a tag pin: %q", c)
				}
			}
		})
	}
}

func TestDoctorTakesACheckoutAtItsTagAsOnIt(t *testing.T) {
	b, _ := tagBench(t, annotatedTag, cloneAt(annotatedTag))
	g := &isolatedGit{Runner: run.Exec{}}
	if msg, err := checkApps(context.Background(), g, b); err != nil {
		t.Errorf("checkApps = %v, want healthy", err)
	} else if msg != "3 apps checked out" {
		t.Errorf("checkApps = %q", msg)
	}

	other, _ := tagBench(t, annotatedTag, cloneAt(lightweightTag))
	_, err := checkApps(context.Background(), g, other)
	if err == nil || !strings.Contains(err.Error(), "apps/erpnext is on an unknown version, not "+annotatedTag) {
		t.Errorf("checkApps = %v, want erpnext off its tag", err)
	}
}

func TestVersionChangeSwitchesToATagPin(t *testing.T) {
	b, st, _ := vcBench(t)
	up := filepath.Join(filepath.Dir(b.Dir), "up", "erpnext")
	const tag = "v16.0.0"
	git(t, up, "tag", "-a", tag, "-m", tag, "version-16")
	body := fmt.Sprintf(vcToml, filepath.Dir(b.Dir), b.Config.Services.Web.Port)
	writeFile(t, b.Project.Config, strings.Replace(body, "/up/erpnext\"\n", "/up/erpnext\"\nbranch = \""+tag+"\"\n", 1))
	b, err := Open(b.Dir)
	if err != nil {
		t.Fatal(err)
	}
	var progress bytes.Buffer
	if err := ApplyVersionChange(context.Background(), newVCRunner(b), b, st, vcOpts(t, &progress)); err != nil {
		t.Fatalf("ApplyVersionChange: %v\n%s", err, progress.String())
	}
	checkDetachedAt(t, b, up, tag)
	if again := compute(t, b, loadState(t, b.Dir)); !again.Empty() {
		t.Errorf("a sync after the change plans %q", kinds(again))
	}
}

// TestBranchPinOnTagBenchPlansNothing checks tagBench itself: the same
// bench pinned to the branch it is on plans nothing.
func TestBranchPinOnTagBenchPlansNothing(t *testing.T) {
	b, _ := tagBench(t, "version-15", cloneAt("version-15"))
	if plan := compute(t, b, loadState(t, b.Dir)); !plan.Empty() {
		t.Errorf("a checkout on its branch planned %q", kinds(plan))
	}
}
