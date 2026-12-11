package env

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/run"
)

// appRooted returns a bench whose project root is apart from the bench
// directory, as an app project keeps it in .weg/bench.
func appRooted(t *testing.T) Bench {
	t.Helper()
	b, tmp := newBench(t, benchToml)
	b.Project.Root = filepath.Join(tmp, "proj")
	b.Dir = filepath.Join(b.Project.Root, ".weg", "bench")
	b.Frappe = frappe.BenchAt(b.Dir)
	return b
}

// The state, the run files and .weg/.gitignore live under the project
// root; the bench gets its own directories and no .weg of its own.
func TestApplyKeepsStateUnderTheRoot(t *testing.T) {
	b := appRooted(t)
	if err := os.MkdirAll(b.linkTarget("mine"), 0o755); err != nil {
		t.Fatal(err)
	}
	plan := Plan{Steps: []Step{
		{ID: "layout", Kind: KindLayout},
		{ID: "fetch-app:mine", Kind: KindFetchApp, Target: "mine"},
	}}
	var buf bytes.Buffer
	if err := Apply(context.Background(), &run.Fake{}, b, plan, applyOpts(t, &buf)); err != nil {
		t.Fatalf("Apply: %v\n%s", err, buf.String())
	}
	root := b.Project.Root
	for _, path := range []string{
		filepath.Join(root, ".weg", "state.json"),
		filepath.Join(root, ".weg", ".gitignore"),
		filepath.Join(b.Dir, "apps"),
		filepath.Join(b.Dir, "sites"),
	} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(b.Dir, ".weg")); !os.IsNotExist(err) {
		t.Errorf("the bench has a .weg of its own: %v", err)
	}
	if st := loadState(t, root); !slices.Contains(st.Apps, "mine") {
		t.Errorf("state under the root records apps %q, want mine", st.Apps)
	}
	p := &prober{b: b}
	if err := p.layout(); err != nil || len(p.plan.Steps) != 0 {
		t.Errorf("layout probe after apply = %+v, %v; want nothing to do", p.plan.Steps, err)
	}
}

// A backup lives under the project root and its record is relative to
// the root, where the state that holds it lives.
func TestBackupRecordRelativeToTheRoot(t *testing.T) {
	b := appRooted(t)
	rel := filepath.Join(BackupRoot, "one.localhost", "20260102T030405Z")
	writeFile(t, filepath.Join(b.Project.Root, rel, "x-database.sql.gz"), "")
	rec, err := BackupAt(b, rel)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Dir != rel || rec.Database != filepath.Join(rel, "x-database.sql.gz") {
		t.Errorf("record = %+v, want paths relative to the root under %s", rec, rel)
	}
	if got, want := b.abs(rec.Database), filepath.Join(b.Project.Root, rel, "x-database.sql.gz"); got != want {
		t.Errorf("abs = %q, want %q", got, want)
	}
}
