package shell

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

// newBench makes a bench with two sites, so that no site is chosen unless
// WEG_SITE names one. The commands install the Frappe helper in the user
// cache, so HOME (macOS) and XDG_CACHE_HOME (Linux) point into the test.
func newBench(t *testing.T, sites string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	write := func(name, body string) {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("weg.toml", benchHead+sites)
	write("apps/frappe/frappe/__init__.py", "__version__ = \"15.0.0\"\n")
	write("env/bin/python", "")
	for _, s := range []string{"a.localhost", "b.localhost"} {
		write("sites/"+s+"/site_config.json", "{}")
	}
	t.Chdir(root)
}

const benchHead = `[frappe]
version = "15"
database = "mariadb"

[apps.frappe]
url = "https://github.com/frappe/frappe"
branch = "version-15"

`

const twoSites = `[[sites]]
name = "a.localhost"
apps = ["frappe"]

[[sites]]
name = "b.localhost"
apps = ["frappe"]
`

func benchArgv(t *testing.T, fake *run.Fake) string {
	t.Helper()
	calls := fake.Calls()
	if len(calls) != 1 {
		t.Fatalf("calls: %d", len(calls))
	}
	if !calls[0].Foreground {
		t.Error("not run in the foreground")
	}
	for _, kv := range calls[0].Env {
		if v, ok := strings.CutPrefix(kv, "WEG_FRAPPE_ARGV="); ok {
			return v
		}
	}
	t.Fatal("no WEG_FRAPPE_ARGV")
	return ""
}

func TestBenchWithoutAChosenSitePassesArgsUnchanged(t *testing.T) {
	newBench(t, twoSites)
	f, _, _, _ := testFactory()
	fake := &run.Fake{}
	fake.Register(".", "", 0)
	f.Runner = fake
	cmd := NewCmdBench(f, nil)
	cmd.SetArgs([]string{"--", "migrate"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := benchArgv(t, fake); !strings.HasSuffix(got, `"frappe","migrate"]`) {
		t.Fatalf("got %s", got)
	}
}

func TestBenchGivesSiteCommandsTheDefaultSite(t *testing.T) {
	newBench(t, strings.Replace(twoSites, "name = \"b.localhost\"", "name = \"b.localhost\"\ndefault = true", 1))
	f, _, _, _ := testFactory()
	fake := &run.Fake{}
	fake.Register(".", "", 0)
	f.Runner = fake
	cmd := NewCmdBench(f, nil)
	cmd.SetArgs([]string{"migrate"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := benchArgv(t, fake); !strings.HasSuffix(got, `"frappe","--site","b.localhost","migrate"]`) {
		t.Fatalf("got %s", got)
	}
}

func TestBenchExitStatusPassesThrough(t *testing.T) {
	newBench(t, twoSites)
	f, _, _, _ := testFactory()
	fake := &run.Fake{}
	fake.Register(".", "", 3)
	f.Runner = fake
	cmd := NewCmdBench(f, nil)
	cmd.SetArgs([]string{"x"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	err := cmd.Execute()
	if errs.ExitCode(err) != 3 {
		t.Fatalf("got %v", err)
	}
}

func TestBenchHelpIsNotForwarded(t *testing.T) {
	fake, out := &run.Fake{}, &strings.Builder{}
	fac, _, _, _ := testFactory()
	fac.Runner = fake
	cmd := NewCmdBench(fac, nil)
	cmd.SetOut(out)
	cmd.SetArgs([]string{"--help"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if len(fake.Calls()) != 0 || !strings.Contains(out.String(), "weg bench") {
		t.Fatalf("calls=%d out=%q", len(fake.Calls()), out.String())
	}
}
