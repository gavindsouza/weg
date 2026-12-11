package scaffold

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/pyproject"
	"github.com/gavindsouza/weg/internal/run"
)

func ciFixture(t *testing.T, name string) ([]int, []string) {
	t.Helper()
	return detectCI(filepath.Join("testdata", "ci", name))
}

func TestCIMatrix(t *testing.T) {
	versions, dbs := ciFixture(t, "matrix")
	if want := []int{15, 16}; !reflect.DeepEqual(versions, want) {
		t.Errorf("versions = %v, want %v (develop is dropped)", versions, want)
	}
	if want := []string{"mariadb"}; !reflect.DeepEqual(dbs, want) {
		t.Errorf("databases = %v, want %v", dbs, want)
	}
}

func TestCIStandaloneStyle(t *testing.T) {
	versions, dbs := ciFixture(t, "standalone")
	if want := []int{15, 16}; !reflect.DeepEqual(versions, want) {
		t.Errorf("versions = %v, want %v", versions, want)
	}
	if want := []string{"mariadb", "postgres"}; !reflect.DeepEqual(dbs, want) {
		t.Errorf("databases = %v, want %v", dbs, want)
	}
}

func TestCINoWorkflows(t *testing.T) {
	versions, dbs := ciFixture(t, "none")
	if versions != nil || dbs != nil {
		t.Errorf("got versions=%v databases=%v, want nil", versions, dbs)
	}
}

func TestCIIgnoresMatrixRefs(t *testing.T) {
	if versions, _ := ciFixture(t, "matrixrefs"); versions != nil {
		t.Errorf("versions = %v from matrix references, want none", versions)
	}
}

func TestCISheetsStyle(t *testing.T) {
	versions, dbs := ciFixture(t, "sheets")
	if want := []int{15, 16}; !reflect.DeepEqual(versions, want) {
		t.Errorf("versions = %v, want %v", versions, want)
	}
	if want := []string{"mariadb"}; !reflect.DeepEqual(dbs, want) {
		t.Errorf("databases = %v, want %v", dbs, want)
	}
}

func TestDetectAppReadsALegacyPyproject(t *testing.T) {
	got, err := DetectApp(filepath.Join("testdata", "app", "legacy"))
	if err != nil {
		t.Fatal(err)
	}
	want := AppFacts{
		Name: "my-app", Module: "my_app", AppName: "my_app", HasToolWeg: true,
		Legacy: pyproject.LegacyWeg{
			CompatibilityFrappe:    []string{"15", "16"},
			CompatibilityDatabases: []string{"mariadb"},
			DevFrappe:              "15",
			DevDatabase:            "mariadb",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DetectApp = %+v\nwant %+v", got, want)
	}
}

func TestDetectAppReadsAFreshPyproject(t *testing.T) {
	got, err := DetectApp(filepath.Join("testdata", "app", "fresh"))
	if err != nil {
		t.Fatal(err)
	}
	want := AppFacts{Name: "shop", Module: "shop", AppName: "shop"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DetectApp = %+v, want %+v", got, want)
	}
}

func TestDetectAppWithoutPyprojectIsAUsageError(t *testing.T) {
	_, err := DetectApp(filepath.Join("testdata", "app", "nopyproject"))
	if err == nil || errs.ExitCode(err) != errs.ExitUsage || !strings.Contains(err.Error(), "pyproject.toml") {
		t.Errorf("err = %v, want a usage error naming the missing pyproject.toml", err)
	}
}

// benchFixture lays out the bench of the init acceptance script plus a
// cloned app, a linked app, an app without a remote and a stray file.
func benchFixture(t *testing.T) (dir, linked string) {
	t.Helper()
	dir = t.TempDir()
	linked = t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("apps/frappe/frappe/__init__.py", "__version__ = \"15.0.0\"\n")
	write("apps/erpnext/erpnext/__init__.py", "")
	write("apps/local/local/__init__.py", "")
	write("apps/README", "not an app")
	write("sites/site1.localhost/site_config.json", `{"db_name": "site1"}`)
	write("sites/assets/.keep", "")
	write("sites/common_site_config.json", `{"default_site": "site1.localhost"}`)
	if err := os.Symlink(linked, filepath.Join(dir, "apps", "mine")); err != nil {
		t.Fatal(err)
	}
	return dir, linked
}

func TestDetectBench(t *testing.T) {
	dir, linked := benchFixture(t)
	r := &run.Fake{}
	erp := filepath.Join(dir, "apps", "erpnext")
	r.Register(`^git -C `+erp+` remote get-url origin$`, "https://github.com/frappe/erpnext\n", 0)
	r.Register(`^git -C `+erp+` rev-parse --abbrev-ref HEAD$`, "version-15\n", 0)
	r.Register(`remote get-url origin$`, "", 2)
	r.Register(`rev-parse --abbrev-ref HEAD$`, "HEAD\n", 0)

	got, err := DetectBench(context.Background(), r, dir)
	if err != nil {
		t.Fatal(err)
	}
	want := BenchFacts{
		Frappe: 15,
		Apps: []FoundApp{
			{Name: "erpnext", URL: "https://github.com/frappe/erpnext", Branch: "version-15"},
			{Name: "local"},
			{Name: "mine", Path: linked},
		},
		Sites:       []string{"site1.localhost"},
		DefaultSite: "site1.localhost",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DetectBench = %+v\nwant %+v", got, want)
	}
	for _, c := range r.Calls() {
		if strings.Contains(strings.Join(c.Args, " "), "mine") {
			t.Errorf("git was asked about the linked app: %v", c.Args)
		}
	}
}

func TestDetectBenchNeedsFrappe(t *testing.T) {
	_, err := DetectBench(context.Background(), &run.Fake{}, t.TempDir())
	if err == nil || errs.ExitCode(err) != errs.ExitUsage {
		t.Errorf("err = %v, want a usage error", err)
	}
}

func TestBenchDataFromRefusesAnAppWithNeitherRemoteNorLink(t *testing.T) {
	dir, _ := benchFixture(t)
	r := &run.Fake{}
	r.Register(`remote get-url origin$`, "", 2)
	r.Register(`rev-parse`, "main\n", 0)
	facts, err := DetectBench(context.Background(), r, dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = BenchDataFrom(facts, 15)
	if err == nil || !strings.Contains(err.Error(), "[apps.erpnext]") || !strings.Contains(err.Error(), "path") {
		t.Fatalf("err = %v, want one naming the [apps.erpnext] path or url edit", err)
	}
}

func TestBenchDataFromFillsTheTemplate(t *testing.T) {
	facts := BenchFacts{
		Apps: []FoundApp{
			{Name: "erpnext", URL: "https://github.com/frappe/erpnext", Branch: "version-15"},
			{Name: "mine", Path: "/src/mine"},
		},
		Sites:       []string{"a.localhost", "b.localhost"},
		DefaultSite: "b.localhost",
	}
	d, err := BenchDataFrom(facts, 15)
	if err != nil {
		t.Fatal(err)
	}
	want := BenchData{
		Frappe: 15,
		Apps: []BenchApp{
			{Name: "erpnext", URL: "https://github.com/frappe/erpnext", Branch: "version-15"},
			{Name: "mine", Path: "/src/mine"},
		},
		Sites: []BenchSite{{Name: "a.localhost"}, {Name: "b.localhost", Default: true}},
	}
	if !reflect.DeepEqual(d, want) {
		t.Errorf("BenchDataFrom = %+v\nwant %+v", d, want)
	}
	if _, err := Bench(d); err != nil {
		t.Errorf("the template refuses the data: %v", err)
	}
}
