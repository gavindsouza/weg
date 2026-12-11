package scaffold

import (
	"bytes"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func appData(frappe int, majors ...int) AppData {
	return AppData{
		Name: "my-app", Module: "my_app", Description: "A \"quoted\" app", Author: "Ada Lovelace",
		Email: "ada@example.com", Frappe: frappe, Majors: majors,
	}
}

type goldenCase struct {
	name  string
	files func(t *testing.T) []File
}

func goldenCases() []goldenCase {
	app := func(d AppData, ci bool) func(*testing.T) []File {
		return func(t *testing.T) []File {
			t.Helper()
			files, err := App(d, ci)
			if err != nil {
				t.Fatal(err)
			}
			return files
		}
	}
	return []goldenCase{
		{"app-v15", app(appData(15), true)},
		{"app-v16", app(appData(16, 15, 16), true)},
		{"app-v16-no-ci", app(appData(16), false)},
		{"bench-v16", func(t *testing.T) []File {
			t.Helper()
			files, err := Bench(BenchData{
				Frappe: 16,
				Apps: []BenchApp{
					{Name: "hrms", URL: "https://github.com/frappe/hrms", Branch: "version-16"},
					{Name: "shop", Path: "../shop"},
				},
				Sites: []BenchSite{
					{Name: "shop.localhost", Default: true, Apps: []string{"frappe", "hrms", "shop"}},
					{Name: "scratch.localhost"},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			return files
		}},
		{"testbench-v15", func(t *testing.T) []File {
			t.Helper()
			data, err := TestBench(TestBenchData{
				Frappe: 15, AppName: "shop", AppPath: "/work/shop",
				Others: []BenchApp{{Name: "payments", URL: "https://github.com/frappe/payments", Branch: "version-15"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			return []File{{Path: "weg.toml", Data: data}}
		}},
		{"testbench-v16-frappe-url", func(t *testing.T) []File {
			t.Helper()
			data, err := TestBench(TestBenchData{
				Frappe: 16, FrappeURL: "/work/upstream", AppName: "my_app", AppPath: "/work/my-app",
			})
			if err != nil {
				t.Fatal(err)
			}
			return []File{{Path: "weg.toml", Data: data}}
		}},
	}
}

func TestGolden(t *testing.T) {
	for _, c := range goldenCases() {
		t.Run(c.name, func(t *testing.T) {
			files := c.files(t)
			dir := filepath.Join("testdata", "golden", c.name)
			var got []string
			for _, f := range files {
				got = append(got, f.Path)
				golden := filepath.Join(dir, filepath.FromSlash(f.Path)+".golden")
				if *update {
					if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(golden, f.Data, 0o644); err != nil {
						t.Fatal(err)
					}
				}
				want, err := os.ReadFile(golden)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(f.Data, want) {
					t.Errorf("%s differs from %s:\n%s", f.Path, golden, Diff(want, f.Data))
				}
			}
			if want := goldenPaths(t, dir); !slices.Equal(slices.Sorted(slices.Values(got)), want) {
				t.Errorf("files rendered %v, golden directory holds %v", got, want)
			}
		})
	}
}

// AppIgnore is the .gitignore App writes.
func TestAppIgnoreIsTheAppGitignore(t *testing.T) {
	got, err := AppIgnore()
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "golden", "app-v16", ".gitignore.golden"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("AppIgnore differs from the app's .gitignore:\n%s", Diff(want, got))
	}
}

func goldenPaths(t *testing.T, dir string) []string {
	t.Helper()
	var paths []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		paths = append(paths, strings.TrimSuffix(filepath.ToSlash(rel), ".golden"))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(paths)
	return paths
}

// Every rendered pyproject.toml and weg.toml reads back through the config
// decoder and validates.
func TestRenderedConfigsValidate(t *testing.T) {
	for _, c := range goldenCases() {
		t.Run(c.name, func(t *testing.T) {
			for _, f := range c.files(t) {
				if base := filepath.Base(f.Path); base != "pyproject.toml" && base != "weg.toml" {
					continue
				}
				cfg, err := wegtoml.Decode(f.Path, f.Data)
				if err != nil {
					t.Fatalf("%s: %v", f.Path, err)
				}
				if err := wegtoml.Validate(cfg); err != nil {
					t.Errorf("%s: %v", f.Path, err)
				}
				if len(cfg.Sites) == 0 || len(cfg.Apps) == 0 {
					t.Errorf("%s decoded without sites or apps: %+v", f.Path, cfg)
				}
			}
		})
	}
}

func TestToolWegReplacesIntoAnExistingPyproject(t *testing.T) {
	block, err := ToolWeg(appData(16))
	if err != nil {
		t.Fatal(err)
	}
	old := "[project]\nname = \"my-app\"\n\n[tool.weg.dev]\nfrappe = \"15\"\n\n[tool.ruff]\nline-length = 99\n"
	out, err := wegtoml.ReplaceToolWeg([]byte(old), block)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := wegtoml.Decode("pyproject.toml", out)
	if err != nil || wegtoml.Validate(cfg) != nil {
		t.Fatalf("result does not validate: %v", err)
	}
	if cfg.ProjectApp() != "my_app" || cfg.Frappe.Version != "16" {
		t.Errorf("config = %+v", cfg)
	}
}

func TestModule(t *testing.T) {
	good := map[string]string{"my-app": "my_app", "My App!": "myapp", "shop": "shop", "A_b-C": "a_b_c", "_x": "_x"}
	for in, want := range good {
		if got, err := Module(in); err != nil || got != want {
			t.Errorf("Module(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "!!!", "9lives", "1", "frappe", "Frappe", "fr-appe"[:0]} {
		_, err := Module(in)
		if err == nil || errs.ExitCode(err) != errs.ExitUsage {
			t.Errorf("Module(%q) = %v; want a usage error", in, err)
		}
	}
}

func TestTitle(t *testing.T) {
	for in, want := range map[string]string{"my-app": "My App", "shop": "Shop", "a_bC-d": "A Bc D", "": ""} {
		if got := Title(in); got != want {
			t.Errorf("Title(%q) = %q; want %q", in, got, want)
		}
	}
}

func TestMatrix(t *testing.T) {
	rows, err := Matrix([]int{16, 15, 16})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Version != "15" || rows[1].Version != "16" {
		t.Fatalf("rows = %+v", rows)
	}
	for _, r := range rows {
		if r.Branch == "" || r.Python == "" || r.Node == "" {
			t.Errorf("row without compat data: %+v", r)
		}
	}
	for _, bad := range [][]int{nil, {99}} {
		if _, err := Matrix(bad); err == nil {
			t.Errorf("Matrix(%v) accepted", bad)
		}
	}
}

func TestAppRefusesBadData(t *testing.T) {
	cases := map[string]func(*AppData){
		"no name":           func(d *AppData) { d.Name = "" },
		"module not clean":  func(d *AppData) { d.Module = "My-App" },
		"module is frappe":  func(d *AppData) { d.Module = "frappe" },
		"unsupported major": func(d *AppData) { d.Frappe, d.Majors = 14, nil },
		"dev not in range":  func(d *AppData) { d.Majors = []int{16} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			d := appData(15)
			mutate(&d)
			if _, err := App(d, true); err == nil {
				t.Error("accepted")
			}
		})
	}
}

func TestBenchRefusesBadApps(t *testing.T) {
	for name, app := range map[string]BenchApp{
		"frappe":  {Name: "frappe", URL: "u"},
		"no name": {URL: "u"},
		"neither": {Name: "x"},
		"both":    {Name: "x", URL: "u", Path: "p"},
	} {
		if _, err := Bench(BenchData{Frappe: 16, Apps: []BenchApp{app}}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := TestBench(TestBenchData{Frappe: 16, AppName: "x", AppPath: "rel"}); err == nil {
		t.Error("accepted a relative app path")
	}
}
