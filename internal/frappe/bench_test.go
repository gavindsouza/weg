package frappe

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/project"
)

// benchLayout makes a bench layout at a temp dir with the given weg.toml,
// sites with a site_config.json, and env/bin/python.
func benchLayout(t *testing.T, toml string, sites ...string) string {
	t.Helper()
	dir := physicalTempDir(t)
	writeFile(t, filepath.Join(dir, "weg.toml"), toml, 0o644)
	writeFile(t, filepath.Join(dir, "env", "bin", "python"), "#!/bin/sh\n", 0o755)
	for _, s := range sites {
		writeFile(t, filepath.Join(dir, "sites", s, "site_config.json"), "{}\n", 0o644)
	}
	return dir
}

func TestResolveBenchFromASubdirectory(t *testing.T) {
	dir := benchLayout(t, benchToml, "site1")
	b, p, err := ResolveBench(filepath.Join(dir, "sites", "site1"))
	if err != nil {
		t.Fatal(err)
	}
	if b.Dir != dir || p.Layout != project.Bench || b.Wrapper != nil {
		t.Errorf("bench %+v project %+v", b, p)
	}
	if b.Python() != filepath.Join(dir, "env", "bin", "python") || b.SitesDir() != filepath.Join(dir, "sites") {
		t.Errorf("python %s sites %s", b.Python(), b.SitesDir())
	}
}

func TestResolveBenchAppLayoutUsesDotWegBench(t *testing.T) {
	dir := physicalTempDir(t)
	writeFile(t, filepath.Join(dir, "pyproject.toml"),
		"[project]\nname = \"mine\"\n\n[tool.weg.frappe]\nversion = \"16\"\n", 0o644)
	writeFile(t, filepath.Join(dir, ".weg", "bench", "env", "bin", "python"), "#!/bin/sh\n", 0o755)
	b, p, err := ResolveBench(dir)
	if err != nil {
		t.Fatal(err)
	}
	if p.Layout != project.App || b.Dir != filepath.Join(dir, ".weg", "bench") {
		t.Errorf("bench %+v project %+v", b, p)
	}
}

func TestResolveBenchDevboxAddsTheWrapper(t *testing.T) {
	dir := benchLayout(t, benchToml)
	writeFile(t, filepath.Join(dir, "devbox.json"), "{}\n", 0o644)
	b, _, err := ResolveBench(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"devbox", "run", "-c", dir, "--"}
	if !reflect.DeepEqual(b.Wrapper, want) {
		t.Errorf("wrapper = %q, want %q", b.Wrapper, want)
	}
}

func TestResolveBenchWithoutEnvironmentPointsAtSync(t *testing.T) {
	dir := physicalTempDir(t)
	writeFile(t, filepath.Join(dir, "weg.toml"), benchToml, 0o644)
	_, _, err := ResolveBench(dir)
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeConfig || e.Exit != errs.ExitFailure {
		t.Fatalf("error = %v, want a config failure", err)
	}
	if !strings.Contains(e.Message, filepath.Join(dir, "env", "bin", "python")) || e.Hint != "weg sync" {
		t.Errorf("message %q hint %q", e.Message, e.Hint)
	}
}

func TestResolveBenchOutsideAProject(t *testing.T) {
	_, _, err := ResolveBench(physicalTempDir(t))
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeNoProject {
		t.Fatalf("error = %v, want no_project", err)
	}
}

func TestResolveSite(t *testing.T) {
	const twoSites = "[frappe]\nversion = \"15\"\n\n[[sites]]\nname = \"a\"\n\n[[sites]]\nname = \"b\"\n"
	const twoWithDefault = "[frappe]\nversion = \"15\"\n\n[[sites]]\nname = \"a\"\n\n" +
		"[[sites]]\nname = \"b\"\ndefault = true\n"
	const noSites = "[frappe]\nversion = \"15\"\n"
	tests := []struct {
		name, toml, flag, env string
		sites                 []string
		want, wantCode        string
		wantInMessage         []string
	}{
		{name: "flag wins", toml: twoWithDefault, flag: "a", env: "b", sites: []string{"a", "b"}, want: "a"},
		{name: "WEG_SITE before config", toml: twoWithDefault, env: "a", sites: []string{"a", "b"}, want: "a"},
		{name: "default site", toml: twoWithDefault, sites: []string{"a", "b"}, want: "b"},
		{name: "lone site", toml: benchToml, sites: []string{"site1"}, want: "site1"},
		{
			name: "several without a default", toml: twoSites, sites: []string{"a", "b"},
			wantCode: errs.CodeNoSite, wantInMessage: []string{"a, b", "--site", "WEG_SITE"},
		},
		{
			name: "no site", toml: noSites,
			wantCode: errs.CodeNoSite, wantInMessage: []string{"--site", "WEG_SITE"},
		},
		{
			name: "missing site_config.json", toml: benchToml, flag: "other", sites: []string{"site1"},
			wantCode: errs.CodeSiteMissing, wantInMessage: []string{filepath.Join("sites", "other", "site_config.json")},
		},
		{
			name: "WEG_SITE names a missing site", toml: benchToml, env: "typo.local", sites: []string{"site1"},
			wantCode: errs.CodeSiteMissing, wantInMessage: []string{filepath.Join("sites", "typo.local", "site_config.json")},
		},
		{
			name: "default site is missing", toml: "[frappe]\nversion = \"15\"\n\n[[sites]]\nname = \"gone\"\n",
			sites:    []string{"site1"},
			wantCode: errs.CodeSiteMissing, wantInMessage: []string{filepath.Join("sites", "gone", "site_config.json")},
		},
		{
			name: "a path is not a site name", toml: benchToml, flag: "../site1", sites: []string{"site1"},
			wantCode: errs.CodeUsage, wantInMessage: []string{"../site1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := benchLayout(t, tt.toml, tt.sites...)
			b, p, err := ResolveBench(dir)
			if err != nil {
				t.Fatal(err)
			}
			getenv := func(key string) string {
				if key == SiteEnv {
					return tt.env
				}
				return ""
			}
			got, err := ResolveSite(p, b, tt.flag, getenv)
			if tt.wantCode == "" {
				if err != nil || got != tt.want {
					t.Fatalf("site = %q, %v; want %q", got, err, tt.want)
				}
				return
			}
			var e *errs.Error
			if !errors.As(err, &e) || e.Code != tt.wantCode || e.Exit != errs.ExitUsage {
				t.Fatalf("error = %v, want a usage error with code %s", err, tt.wantCode)
			}
			for _, part := range tt.wantInMessage {
				if !strings.Contains(e.Message, part) {
					t.Errorf("message %q lacks %q", e.Message, part)
				}
			}
		})
	}
}

func TestResolveSiteReadsToolWegInAnAppLayout(t *testing.T) {
	dir := physicalTempDir(t)
	writeFile(t, filepath.Join(dir, "pyproject.toml"), "[project]\nname = \"mine\"\n\n"+
		"[tool.weg.frappe]\nversion = \"16\"\n\n[[tool.weg.sites]]\nname = \"app.localhost\"\n", 0o644)
	bench := filepath.Join(dir, ".weg", "bench")
	writeFile(t, filepath.Join(bench, "env", "bin", "python"), "#!/bin/sh\n", 0o755)
	writeFile(t, filepath.Join(bench, "sites", "app.localhost", "site_config.json"), "{}\n", 0o644)
	b, p, err := ResolveBench(dir)
	if err != nil {
		t.Fatal(err)
	}
	site, err := ResolveSite(p, b, "", func(string) string { return "" })
	if err != nil || site != "app.localhost" {
		t.Fatalf("site = %q, %v", site, err)
	}
}
