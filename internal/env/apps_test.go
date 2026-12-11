package env

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
	"github.com/gavindsouza/weg/internal/run"
)

// appsToml has two apps, one of them on a site, with comments to keep.
const appsToml = `# The bench of the app tests.
[bench]
name = "legacy"

[frappe]
version = "15"
database = "mariadb"

[apps.frappe]
url = "https://github.com/frappe/frappe"
branch = "version-15"

# The shop app.
[apps.shop]
url = "https://github.com/example/shop"
branch = "main"

[[sites]]
name = "one.localhost"
default = true
apps = ["frappe"]
`

func TestAddAppKeepsTheFileAndPreviewWritesNothing(t *testing.T) {
	b, _ := newBench(t, appsToml)
	app := wegtoml.AppSettings{URL: "https://github.com/example/crm", Branch: "main"}

	nb, err := PreviewApp(b, "crm", app)
	if err != nil {
		t.Fatal(err)
	}
	if nb.Config.Apps["crm"] != app || nb.Apps[len(nb.Apps)-1] != "crm" {
		t.Errorf("preview bench = %+v, %v", nb.Config.Apps["crm"], nb.Apps)
	}
	if got := string(readBytes(t, b.Project.Config)); got != appsToml {
		t.Errorf("preview wrote weg.toml:\n%s", got)
	}

	if _, err = AddApp(b, "crm", app); err != nil {
		t.Fatal(err)
	}
	got := string(readBytes(t, b.Project.Config))
	for _, want := range []string{
		"# The bench of the app tests.", "[bench]", "# The shop app.", "[apps.crm]",
		`url = "https://github.com/example/crm"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("weg.toml lacks %q:\n%s", want, got)
		}
	}
	if _, err = AddApp(b, "crm", app); err == nil {
		t.Error("adding an app twice succeeded")
	}
}

// removeBench is appsToml on disk with a clean checkout of shop, a venv and
// a state that records shop.
func removeBench(t *testing.T, toml string) (Bench, *run.Fake) {
	t.Helper()
	b, _ := newBench(t, toml)
	gitApp(t, b.appDir("shop"), "main")
	writeFile(t, filepath.Join(b.Dir, "env", "bin", "python"), "")
	writeFile(t, b.appsTxtPath(), "frappe\nshop\n")
	err := state.Update(b.Project.Root, func(st *state.State) error {
		st.Apps = []string{"frappe", "shop"}
		st.Env = &state.Env{Installed: map[string]string{"shop": "abc"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	f := &run.Fake{}
	f.Register(`status --porcelain$`, "", 0)
	f.Register(`uv pip uninstall`, "", 0)
	return b, f
}

func TestRemoveAppDeletesEverythingItOwns(t *testing.T) {
	b, f := removeBench(t, appsToml)
	var progress bytes.Buffer
	if err := RemoveApp(context.Background(), f, b, "shop", ApplyOptions{Progress: &progress}); err != nil {
		t.Fatal(err)
	}
	cfg := string(readBytes(t, b.Project.Config))
	if strings.Contains(cfg, "shop") || !strings.Contains(cfg, "[bench]") {
		t.Errorf("weg.toml after the removal:\n%s", cfg)
	}
	if got := string(readBytes(t, b.appsTxtPath())); got != "frappe\n" {
		t.Errorf("apps.txt = %q", got)
	}
	if _, err := os.Stat(b.appDir("shop")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("apps/shop still exists: %v", err)
	}
	st := loadState(t, b.Dir)
	if len(st.Apps) != 1 || st.Env.Installed["shop"] != "" {
		t.Errorf("state still records shop: %+v", st)
	}
	ls := lines(f, b.Dir)
	if len(ls) != 2 || !strings.Contains(ls[1], "uv pip uninstall --python env/bin/python shop") {
		t.Errorf("calls = %q", ls)
	}
}

func TestRemoveAppRefusesAnAppASiteHas(t *testing.T) {
	toml := strings.Replace(appsToml, `apps = ["frappe"]`, `apps = ["frappe", "shop"]`, 1)
	b, f := removeBench(t, toml)
	if err := state.Update(b.Project.Root, func(st *state.State) error {
		st.SiteApps = map[string][]string{"one.localhost": {"shop"}, "two.localhost": {"shop"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	err := RemoveApp(context.Background(), f, b, "shop", ApplyOptions{})
	if errs.ExitCode(err) != 3 {
		t.Fatalf("err = %v, exit %d, want exit 3", err, errs.ExitCode(err))
	}
	for _, site := range []string{"one", "two"} {
		want := "weg site uninstall-app " + site + ".localhost shop"
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
	cfg := string(readBytes(t, b.Project.Config))
	if len(f.Calls()) != 0 || !fsExists(b.appDir("shop")) || !strings.Contains(cfg, "shop") {
		t.Errorf("a refused removal changed something: %d calls", len(f.Calls()))
	}
}

func TestRemoveAppRefusesADirtyCheckout(t *testing.T) {
	b, _ := removeBench(t, appsToml)
	f := &run.Fake{}
	f.Register(`status --porcelain$`, " M hooks.py\n", 0)
	err := RemoveApp(context.Background(), f, b, "shop", ApplyOptions{})
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeUncommittedChanges || errs.ExitCode(err) != 3 {
		t.Fatalf("err = %v, want an uncommitted_changes refusal", err)
	}
	if !fsExists(b.appDir("shop")) || len(f.Calls()) != 1 {
		t.Errorf("a refused removal changed something: %q", lines(f, b.Dir))
	}
}

func TestRemoveAppRefusesFrappeAndUnknownApps(t *testing.T) {
	b, f := removeBench(t, appsToml)
	for _, name := range []string{"frappe", "nope"} {
		if err := RemoveApp(context.Background(), f, b, name, ApplyOptions{}); errs.ExitCode(err) != 2 {
			t.Errorf("RemoveApp(%s) = %v, want a usage error", name, err)
		}
	}
}

func TestRemoveAppOfALinkedAppKeepsTheTarget(t *testing.T) {
	toml := strings.Replace(appsToml, `url = "https://github.com/example/shop"`, `path = "../mine"`, 1)
	b, tmp := newBench(t, toml)
	writeFile(t, filepath.Join(tmp, "mine", "hooks.py"), "x")
	symlink(t, filepath.Join(tmp, "mine"), b.appDir("shop"))
	f := &run.Fake{}
	if err := RemoveApp(context.Background(), f, b, "shop", ApplyOptions{}); err != nil {
		t.Fatal(err)
	}
	if fsExists(b.appDir("shop")) || !fsExists(filepath.Join(tmp, "mine", "hooks.py")) {
		t.Error("the link was not removed alone")
	}
}

func fsExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
