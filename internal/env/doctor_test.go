package env

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/toolchain"
)

// machine is a toolchain environment that never reads the host: every
// tool is on PATH when have is set, and none is anywhere else.
func machine(t *testing.T, have bool) *toolchain.Env {
	t.Helper()
	home := t.TempDir()
	return &toolchain.Env{
		Getenv: func(k string) string {
			if k == "HOME" {
				return home
			}
			return ""
		},
		LookPath: func(name string) (string, error) {
			if have {
				return "/bin/" + name, nil
			}
			return "", errors.New("not found")
		},
		Stat:   func(string) (fs.FileInfo, error) { return nil, fs.ErrNotExist },
		GOOS:   "linux",
		GOARCH: "amd64",
	}
}

func checkOf(t *testing.T, r DoctorResult, name string) Check {
	t.Helper()
	for _, c := range r.Checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no check %s in %+v", name, r.Checks)
	return Check{}
}

func TestDoctorPassesOnAHealthyBench(t *testing.T) {
	b, _ := newBench(t, appsToml)
	gitApp(t, b.appDir("frappe"), "version-15")
	gitApp(t, b.appDir("shop"), "main")
	writeFile(t, filepath.Join(b.Dir, "devbox.json"), "{}")
	writeFile(t, filepath.Join(b.Dir, "env", "bin", "python"), "")
	writeFile(t, filepath.Join(b.Dir, "env", "pyvenv.cfg"), "version = 3.11.9\n")
	writeJSON(t, b.siteConfigPath("one.localhost"), map[string]any{})
	writeFile(t, filepath.Join(b.Dir, ".weg", "backups", "one.localhost", "x", "db.sql.gz"), strings.Repeat("x", 2048))
	res, err := Doctor(context.Background(), &run.Fake{}, b.Dir, machine(t, true))
	if err != nil {
		t.Fatal(err)
	}
	if res.Issues != 0 {
		t.Fatalf("issues = %d: %+v", res.Issues, res.Checks)
	}
	want := []string{
		"Config", "Devbox", "nix", "devbox", "uv", "Environment", "Apps", "Sites",
		"Services", "process-compose", "State", "Backups",
	}
	for i, c := range res.Checks {
		if c.Name != want[i] {
			t.Errorf("check %d = %s, want %s", i, c.Name, want[i])
		}
	}
	if c := checkOf(t, res, "Services"); c.Message != "not running" {
		t.Errorf("Services = %+v", c)
	}
}

func TestDoctorReportsEachFailure(t *testing.T) {
	b, _ := newBench(t, appsToml)
	gitApp(t, b.appDir("frappe"), "version-15")
	gitApp(t, b.appDir("shop"), "develop")
	writeFile(t, filepath.Join(b.Dir, "env", "bin", "python"), "")
	writeFile(t, filepath.Join(b.Dir, "env", "pyvenv.cfg"), "version = 3.10.1\n")
	err := state.Update(b.Project.Root, func(st *state.State) error {
		st.VersionChange = &state.VersionChange{From: "15", To: "16", Done: []string{"backup"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := Doctor(context.Background(), &run.Fake{}, b.Dir, machine(t, false))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"Devbox":      "devbox.json is missing",
		"Environment": "Python 3.10",
		"Apps":        "apps/shop is on develop, not main",
		"Sites":       "one.localhost",
		"State":       "from v15 to v16",
		"nix":         "nix",
		"devbox":      "devbox",
		"uv":          "uv",
	} {
		c := checkOf(t, res, name)
		if c.OK || !strings.Contains(c.Message, want) {
			t.Errorf("%s = %+v, want a failure holding %q", name, c, want)
		}
	}
	if res.Issues != 8 {
		t.Errorf("issues = %d, want 8", res.Issues)
	}
	var sb strings.Builder
	if err := res.RenderText(&sb, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sb.String(), "✗ Devbox: devbox.json is missing") || !strings.Contains(sb.String(), "✓ Config: ") {
		t.Errorf("text:\n%s", sb.String())
	}
}

func TestDoctorWithABrokenConfigStillChecksTheRest(t *testing.T) {
	b, _ := newBench(t, appsToml)
	writeFile(t, b.Project.Config, "[frappe\n")
	res, err := Doctor(context.Background(), &run.Fake{}, b.Dir, machine(t, true))
	if err != nil {
		t.Fatal(err)
	}
	if c := checkOf(t, res, "Config"); c.OK {
		t.Errorf("Config = %+v", c)
	}
	for _, c := range res.Checks {
		if c.Name == "Apps" || c.Name == "Sites" || c.Name == "Environment" {
			t.Errorf("%s ran without a config", c.Name)
		}
	}
	checkOf(t, res, "Services")
}

func TestDoctorOutsideProject(t *testing.T) {
	dir := t.TempDir()
	res, err := Doctor(context.Background(), &run.Fake{}, dir, machine(t, true))
	if err != nil {
		t.Fatalf("Doctor outside a project: %v", err)
	}
	if res.Issues != 0 {
		t.Fatalf("issues = %d with every tool present: %+v", res.Issues, res.Checks)
	}
	if len(res.Checks) < 2 || res.Checks[0].Name != "Project" || !res.Checks[0].OK ||
		!strings.Contains(res.Checks[0].Message, "only the toolchain was checked") {
		t.Fatalf("first row is not the passing Project row: %+v", res.Checks)
	}
}

func TestDoctorOutsideProjectMissingTools(t *testing.T) {
	res, err := Doctor(context.Background(), &run.Fake{}, t.TempDir(), machine(t, false))
	if err != nil {
		t.Fatalf("Doctor outside a project: %v", err)
	}
	if res.Issues == 0 {
		t.Fatalf("issues = 0 with every tool missing: %+v", res.Checks)
	}
}
