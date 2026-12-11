package env

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
	"github.com/gavindsouza/weg/internal/project"
	"github.com/gavindsouza/weg/internal/run"
)

// appPyproject is an app layout project's pyproject.toml whose [tool.weg]
// does not name the app itself.
const appPyproject = `[project]
name = "My-App"
version = "0.1.0"

[tool.weg.frappe]
version = "15"
database = "mariadb"

[tool.weg.apps.erpnext]
url = "https://github.com/frappe/erpnext"
branch = "version-15"

[[tool.weg.sites]]
name = "my-app.localhost"
default = true
apps = ["my_app"]
`

// newApp writes pyproject.toml into <tmp>/my-app and opens it. It returns
// the bench and the project root.
func newApp(t *testing.T, pyproject string) (Bench, string) {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(tmp, "my-app")
	writeFile(t, filepath.Join(root, "pyproject.toml"), pyproject)
	writeFile(t, filepath.Join(root, "my_app", "__init__.py"), "__version__ = \"0.1.0\"\n")
	b, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return b, root
}

func TestOpenReadsAnAppLayout(t *testing.T) {
	b, root := newApp(t, appPyproject)
	if p := b.Project; p.Layout != project.App || p.Root != root || p.Config != filepath.Join(root, "pyproject.toml") {
		t.Errorf("project = %+v", b.Project)
	}
	bench := filepath.Join(root, ".weg", "bench")
	if b.Dir != bench || b.Project.BenchDir != bench || b.Frappe.Dir != bench {
		t.Errorf("dirs: %q, %q, %q; want %s", b.Dir, b.Project.BenchDir, b.Frappe.Dir, bench)
	}
	if want := []string{"frappe", "my_app", "erpnext"}; !slices.Equal(b.Apps, want) {
		t.Errorf("Apps = %v, want %v", b.Apps, want)
	}
	if got := b.linkTarget("my_app"); got != root {
		t.Errorf("my_app links to %q, want the project root %s", got, root)
	}
	if b.appDir("my_app") != filepath.Join(bench, "apps", "my_app") || b.linkTarget("erpnext") != "" {
		t.Errorf("appDir = %q, erpnext link = %q", b.appDir("my_app"), b.linkTarget("erpnext"))
	}
	// From inside the app's module too.
	if again, err := Open(filepath.Join(root, "my_app")); err != nil || again.Dir != bench {
		t.Errorf("Open(my_app) = %q, %v", again.Dir, err)
	}
}

// An app the config already points at the root is the project's own app,
// whatever its name; nothing is added.
func TestOpenKeepsTheOwnAppTheConfigNames(t *testing.T) {
	for _, path := range []string{".", "./", "../my-app"} {
		toml := strings.Replace(appPyproject, "[tool.weg.apps.erpnext]",
			"[tool.weg.apps.mine]\npath = \""+path+"\"\n\n[tool.weg.apps.erpnext]", 1)
		toml = strings.Replace(toml, `apps = ["my_app"]`, `apps = ["mine"]`, 1)
		b, root := newApp(t, toml)
		if want := []string{"frappe", "mine", "erpnext"}; !slices.Equal(b.Apps, want) {
			t.Errorf("path %q: Apps = %v, want %v", path, b.Apps, want)
		}
		if got := b.linkTarget("mine"); filepath.Clean(got) != root {
			t.Errorf("path %q: mine links to %q, want %s", path, got, root)
		}
	}
}

// OwnApp names the app linked to the project root: the pyproject's own
// module, or the [tool.weg.apps] entry with that path. A bench layout,
// even one with a path app, has none.
func TestOwnApp(t *testing.T) {
	if b, _ := newApp(t, appPyproject); b.OwnApp() != "my_app" {
		t.Errorf("OwnApp = %q, want my_app", b.OwnApp())
	}
	toml := strings.Replace(appPyproject, "[tool.weg.apps.erpnext]",
		"[tool.weg.apps.mine]\npath = \".\"\n\n[tool.weg.apps.erpnext]", 1)
	if b, _ := newApp(t, toml); b.OwnApp() != "mine" {
		t.Errorf("OwnApp = %q, want mine", b.OwnApp())
	}
	if b, _ := newBench(t, benchToml); b.OwnApp() != "" {
		t.Errorf("bench layout OwnApp = %q, want none", b.OwnApp())
	}
}

func TestOpenRefusesAnAppLayoutWithoutItsOwnApp(t *testing.T) {
	for name, tt := range map[string]struct{ toml, want string }{
		"no name": {
			strings.Replace(strings.Replace(appPyproject, "name = \"My-App\"\n", "", 1), "apps = [\"my_app\"]\n", "", 1),
			"has no [project] name",
		},
		"the name is another app": {
			strings.Replace(appPyproject, "[tool.weg.apps.erpnext]", "[tool.weg.apps.my_app]\npath = \"../elsewhere\"\n\n"+
				"[tool.weg.apps.erpnext]", 1),
			"[tool.weg.apps.my_app] names the project's own app but its path is not the project root",
		},
	} {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "pyproject.toml"), tt.toml)
		_, err := Open(dir)
		if errs.ToPayload(err).Code != errs.CodeConfig || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want a config error saying %q", name, err, tt.want)
		}
	}
}

func TestAppLayoutPlansTheLinkToTheRootAndIgnoresTheBench(t *testing.T) {
	b, root := newApp(t, appPyproject)
	plan, err := Compute(context.Background(), &run.Fake{}, b, &state.State{Version: state.Version})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(plan.Steps, func(s Step) bool { return s.ID == "fetch-app:my_app" })
	if i < 0 {
		t.Fatalf("plan %v has no fetch-app:my_app", kinds(plan))
	}
	if s := plan.Steps[i]; s.Ref != root || !strings.Contains(s.Reason, "apps/my_app is not a link to "+root) {
		t.Errorf("fetch-app:my_app = %+v, want a link to %s", s, root)
	}
	layout := plan.Steps[slices.IndexFunc(plan.Steps, func(s Step) bool { return s.Kind == KindLayout })]
	if !strings.Contains(layout.Reason, "/state.json, /run/, /backups/, /test/, /bench/") {
		t.Errorf("layout reason = %q, want the app layout's ignores", layout.Reason)
	}

	// Applying the layout and the link leaves nothing of either to do.
	if err = os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	apply := Plan{Steps: []Step{layout, plan.Steps[i]}}
	var out bytes.Buffer
	if err = Apply(context.Background(), &run.Fake{}, b, apply, applyOpts(t, &out)); err != nil {
		t.Fatalf("Apply: %v\n%s", err, out.String())
	}
	data, err := os.ReadFile(filepath.Join(root, ".weg", ".gitignore"))
	if err != nil || string(data) != "/state.json\n/run/\n/backups/\n/test/\n/bench/\n" {
		t.Errorf(".weg/.gitignore = %q, %v", data, err)
	}
	link := filepath.Join(root, ".weg", "bench", "apps", "my_app")
	if have, err := os.Readlink(link); err != nil || have != root {
		t.Errorf("%s -> %q, %v; want %s", link, have, err, root)
	}
	p := &prober{b: b}
	if err := p.layout(); err != nil || len(p.plan.Steps) != 0 {
		t.Errorf("layout probe after apply = %+v, %v; want nothing to do", p.plan.Steps, err)
	}
}

// The bench layout's .gitignore keeps the same local files out of git as
// the app layout's, without the app layout's /bench/.
func TestBenchLayoutIgnoresHaveNoBench(t *testing.T) {
	b, _ := newBench(t, benchToml)
	if got := b.gitignore(); got != "/state.json\n/run/\n/backups/\n/test/\n" {
		t.Errorf("gitignore = %q", got)
	}
}

// Adding an app keeps the project's own app in the bench; removing the
// own app is refused before anything changes.
func TestAppLayoutAddAndRemoveKeepTheOwnApp(t *testing.T) {
	b, root := newApp(t, appPyproject)
	nb, err := PreviewApp(b, "hrms", wegtoml.AppSettings{URL: "https://github.com/frappe/hrms"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"frappe", "my_app", "erpnext", "hrms"}; !slices.Equal(nb.Apps, want) {
		t.Errorf("Apps = %v, want %v", nb.Apps, want)
	}
	if got := nb.linkTarget("my_app"); got != root {
		t.Errorf("after add, my_app links to %q, want %s", got, root)
	}
	before, err := os.ReadFile(filepath.Join(root, "pyproject.toml"))
	if err != nil {
		t.Fatal(err)
	}
	fake := &run.Fake{}
	err = RemoveApp(context.Background(), fake, b, "my_app", ApplyOptions{})
	if errs.ExitCode(err) != errs.ExitUsage || !strings.Contains(err.Error(), "the project's own app") {
		t.Errorf("RemoveApp(my_app) = %v, want a usage error", err)
	}
	after, _ := os.ReadFile(filepath.Join(root, "pyproject.toml"))
	if string(after) != string(before) || len(fake.Calls()) != 0 {
		t.Errorf("a refused removal changed pyproject.toml or ran %d processes", len(fake.Calls()))
	}
}
