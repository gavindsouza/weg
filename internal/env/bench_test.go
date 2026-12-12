package env

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

func TestOpenReadsTheBench(t *testing.T) {
	// benchToml keeps the legacy [bench] table; Open loads it.
	b, tmp := newBench(t, benchToml)
	if b.Dir != filepath.Join(tmp, "bench") || b.Project.Root != b.Dir || b.Frappe.Dir != b.Dir {
		t.Errorf("dirs: %q, %q, %q", b.Dir, b.Project.Root, b.Frappe.Dir)
	}
	if b.Profile.Major != 15 || b.Profile.Branch != "version-15" || b.branch("frappe") != "version-15" {
		t.Errorf("profile = %+v", b.Profile)
	}
	if want := []string{"frappe", "erpnext", "mine", "hrms"}; !slices.Equal(b.Apps, want) {
		t.Errorf("Apps = %v, want %v", b.Apps, want)
	}
	if b.linkTarget("mine") != filepath.Join(tmp, "mine") || b.linkTarget("erpnext") != "" {
		t.Errorf("link targets: %q, %q", b.linkTarget("mine"), b.linkTarget("erpnext"))
	}
	// From a subdirectory too.
	sub := filepath.Join(b.Dir, "apps")
	writeFile(t, filepath.Join(sub, ".keep"), "")
	if again, err := Open(sub); err != nil || again.Dir != b.Dir {
		t.Errorf("Open(apps) = %q, %v", again.Dir, err)
	}
}

func TestOpenPutsFrappeFirst(t *testing.T) {
	b, _ := newBench(t, "[frappe]\nversion = \"16\"\n\n[apps.zeta]\nurl = \"u\"\n")
	if want := []string{"frappe", "zeta"}; !slices.Equal(b.Apps, want) {
		t.Errorf("Apps = %v, want %v", b.Apps, want)
	}
	if b.Profile.Major != 16 {
		t.Errorf("profile = %+v", b.Profile)
	}
}

// An older weg's bench directly in .weg/ is refused with the one command
// that re-initialises it, by Find and Open alike.
func TestOpenRefusesAnOldLayout(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "pyproject.toml"), "[project]\nname = \"x\"\n\n[tool.weg.frappe]\nversion = \"15\"\n")
	writeFile(t, filepath.Join(dir, ".weg", "weg.toml"), "[frappe]\nversion = \"15\"\n")
	for name, open := range map[string]func(string) error{
		"Open": func(d string) error { _, err := Open(d); return err },
		"Find": func(d string) error { _, err := Find(d); return err },
	} {
		err := open(dir)
		var e *errs.Error
		if !errors.As(err, &e) || e.Code != errs.CodeOldLayout || errs.ExitCode(err) != errs.ExitUsage ||
			!strings.Contains(e.Message, "Run `weg init` in "+dir) {
			t.Errorf("%s: err = %v, want the old layout error", name, err)
		}
	}
}

func TestOpenNeedsAValidConfigButFindDoesNot(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "weg.toml"), "[frappe]\nversion = \"12\"\n")
	if _, err := Open(dir); err == nil {
		t.Error("Open accepted an unsupported Frappe version")
	}
	if p, err := Find(dir); err != nil || p.BenchDir == "" {
		t.Errorf("Find = %+v, %v", p, err)
	}
	if _, err := Open(t.TempDir()); err == nil {
		t.Error("Open found a project in an empty directory")
	}
}
