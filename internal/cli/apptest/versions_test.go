package apptest

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/scaffold"
)

// branch returns the profile branch of major, so no test spells one.
func branch(t *testing.T, major int) string {
	t.Helper()
	p, err := compat.Lookup(major)
	if err != nil {
		t.Fatal(err)
	}
	return p.Branch
}

func open(t *testing.T, dir string) env.Bench {
	t.Helper()
	b, err := env.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// An app layout's test bench links the project root, clones frappe from
// the project's url, made absolute from the bench when relative, and
// moves the other apps of the default site to the major's branch when
// they are on a version branch.
func TestTestBenchDataInTheAppLayout(t *testing.T) {
	root := filepath.Join(tempDir(t), "my-app")
	v16 := branch(t, 16)
	write(t, filepath.Join(root, "pyproject.toml"), `[project]
name = "my-app"

[tool.weg.frappe]
version = "16"

[tool.weg.apps.frappe]
url = "../../../upstream"
branch = "`+v16+`"

[tool.weg.apps.erpnext]
url = "https://github.com/frappe/erpnext"
branch = "`+v16+`"

[tool.weg.apps.hr-tools]
url = "git@example.com:acme/hr-tools.git"
branch = "main"

[tool.weg.apps.plain]
url = "https://example.com/plain"

[tool.weg.apps.unused]
url = "https://example.com/unused"
branch = "`+v16+`"

[[tool.weg.sites]]
name = "other.localhost"
apps = ["frappe", "unused"]

[[tool.weg.sites]]
name = "my-app.localhost"
default = true
apps = ["frappe", "erpnext", "hr-tools", "plain", "my_app"]
`)
	b := open(t, root)
	got, err := testBenchData(b, "my_app", 15)
	if err != nil {
		t.Fatal(err)
	}
	want := scaffold.TestBenchData{
		Frappe:    15,
		FrappeURL: filepath.Join(filepath.Dir(root), "upstream"),
		AppName:   "my_app",
		AppPath:   root,
		Others: []scaffold.BenchApp{
			{Name: "erpnext", URL: "https://github.com/frappe/erpnext", Branch: branch(t, 15)},
			{Name: "hr-tools", URL: "git@example.com:acme/hr-tools.git", Branch: "main"},
			{Name: "plain", URL: "https://example.com/plain"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("testBenchData =\n%+v\nwant\n%+v", got, want)
	}
	toml, err := scaffold.TestBench(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"url = " + quote(want.FrappeURL) + "\nbranch = " + quote(branch(t, 15)),
		"[apps.my_app]\npath = " + quote(root),
		`apps = ["frappe", "erpnext", "hr-tools", "plain", "my_app"]`,
	} {
		if !strings.Contains(string(toml), line) {
			t.Errorf("weg.toml lacks %q:\n%s", line, toml)
		}
	}
}

func quote(s string) string { return `"` + s + `"` }

// A bench layout's test bench links where apps/<app> really is, and
// clones frappe from the default url when weg.toml names none.
func TestTestBenchDataInTheBenchLayout(t *testing.T) {
	root := tempDir(t)
	code := filepath.Join(tempDir(t), "src", "my-app")
	write(t, filepath.Join(code, "my_app", "__init__.py"), "")
	write(t, filepath.Join(root, "weg.toml"), `[frappe]
version = "15"

[apps.my-app]
path = "`+code+`"

[apps.payments]
url = "https://github.com/frappe/payments"
branch = "develop"

[[sites]]
name = "one.localhost"
apps = ["frappe", "payments", "my-app"]
`)
	if err := os.MkdirAll(filepath.Join(root, "apps"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(code, filepath.Join(root, "apps", "my-app")); err != nil {
		t.Fatal(err)
	}
	got, err := testBenchData(open(t, root), "my-app", 16)
	if err != nil {
		t.Fatal(err)
	}
	want := scaffold.TestBenchData{
		Frappe:  16,
		AppName: "my-app",
		AppPath: code,
		Others:  []scaffold.BenchApp{{Name: "payments", URL: "https://github.com/frappe/payments", Branch: "develop"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("testBenchData =\n%+v\nwant\n%+v", got, want)
	}
	toml, err := scaffold.TestBench(got)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(toml), "url = "+quote(scaffold.DefaultFrappeURL)) {
		t.Errorf("weg.toml does not clone frappe from the default url:\n%s", toml)
	}
	if want := filepath.Join(root, ".weg", "test", "16"); testBenchDir(open(t, root), 16) != want {
		t.Errorf("testBenchDir = %s, want %s", testBenchDir(open(t, root), 16), want)
	}
}

func TestTestBenchDataRefusesAnOtherAppWithoutAURL(t *testing.T) {
	root := tempDir(t)
	write(t, filepath.Join(root, "weg.toml"), `[frappe]
version = "15"

[apps.my-app]
url = "https://example.com/my-app"

[apps.local]
path = "../local"

[[sites]]
name = "one.localhost"
default = true
apps = ["frappe", "local", "my-app"]
`)
	write(t, filepath.Join(root, "apps", "my-app", "my_app", "__init__.py"), "")
	_, err := testBenchData(open(t, root), "my-app", 16)
	if errs.ExitCode(err) != errs.ExitUsage || !strings.Contains(err.Error(), "installs local, which has no url") {
		t.Fatalf("err = %v", err)
	}
}

func TestTestBenchDataNeedsTheAppFetched(t *testing.T) {
	root := tempDir(t)
	write(t, filepath.Join(root, "weg.toml"), benchToml)
	_, err := testBenchData(open(t, root), "my-app", 16)
	if errs.ExitCode(err) != errs.ExitUsage || !strings.Contains(err.Error(), "weg sync fetches it") {
		t.Fatalf("err = %v", err)
	}
}

func TestLocalRelative(t *testing.T) {
	for url, want := range map[string]bool{
		"../upstream":                      true,
		"upstream":                         true,
		"./a/b:c":                          true,
		"":                                 false,
		"/srv/upstream":                    false,
		"https://github.com/frappe/frappe": false,
		"file:///srv/upstream":             false,
		"git@github.com:frappe/frappe.git": false,
		"host:repo":                        false,
		"ssh://git@example.com/acme/x.git": false,
	} {
		if got := localRelative(url); got != want {
			t.Errorf("localRelative(%q) = %v, want %v", url, got, want)
		}
	}
}

func TestFrappeFlagRefusals(t *testing.T) {
	t.Chdir(newAppLayout(t))
	unsupported := strings.Join([]string{"--frappe", "14"}, "=")
	for name, tt := range map[string]struct {
		args []string
		want string
	}{
		"unsupported": {[]string{unsupported}, "not supported"},
		"twice":       {[]string{"--frappe", "16,16"}, "twice"},
		"rm alone":    {[]string{"--rm"}, "--rm removes the benches --frappe builds"},
		"site":        {[]string{"--frappe", "16", "--site", "x.localhost"}, "--site does not go with --frappe"},
	} {
		h := &harness{}
		err := h.run(t, 0, tt.args...)
		if errs.ExitCode(err) != errs.ExitUsage || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want exit 2 with %q", name, err, tt.want)
		}
		if h.fake != nil && len(h.fake.Calls()) != 0 {
			t.Errorf("%s: ran something", name)
		}
	}
}

func TestWriteIfChangedLeavesTheSameBytesAlone(t *testing.T) {
	path := filepath.Join(tempDir(t), "test", "16", "weg.toml")
	if err := writeIfChanged(path, []byte("a\n")); err != nil {
		t.Fatal(err)
	}
	old := time.Unix(1, 0)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if err := writeIfChanged(path, []byte("a\n")); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || !info.ModTime().Equal(old) {
		t.Errorf("the same bytes were written again: %v, %v", info.ModTime(), err)
	}
	if err := writeIfChanged(path, []byte("b\n")); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "b\n" {
		t.Errorf("weg.toml = %q, %v", data, err)
	}
}
