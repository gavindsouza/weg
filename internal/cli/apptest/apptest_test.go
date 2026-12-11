package apptest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

const benchToml = `[frappe]
version = "15"
database = "mariadb"

[apps.frappe]
url = "https://github.com/frappe/frappe"
branch = "version-15"

[apps.my-app]
url = "https://example.com/my-app"

[[sites]]
name = "one.localhost"
default = true
apps = ["frappe", "my-app"]
`

// newBenchLayout writes a bench with frappe and my-app and returns its root.
func newBenchLayout(t *testing.T, siteConfig string) string {
	t.Helper()
	root := tempDir(t)
	write(t, filepath.Join(root, "weg.toml"), benchToml)
	write(t, filepath.Join(root, "apps", "frappe", "frappe", "__init__.py"), "")
	write(t, filepath.Join(root, "apps", "my-app", "my_app", "__init__.py"), "")
	write(t, filepath.Join(root, "env", "bin", "python"), "")
	write(t, filepath.Join(root, "sites", "one.localhost", "site_config.json"), siteConfig)
	return root
}

const appPyproject = `[project]
name = "my-app"
version = "0.1.0"

[tool.weg.frappe]
version = "16"
database = "mariadb"

[[tool.weg.sites]]
name = "my-app.localhost"
default = true
apps = ["frappe", "my_app"]
`

// newAppLayout writes an app layout project whose bench lives in
// .weg/bench and returns its root.
func newAppLayout(t *testing.T) string {
	t.Helper()
	root := filepath.Join(tempDir(t), "my-app")
	write(t, filepath.Join(root, "pyproject.toml"), appPyproject)
	write(t, filepath.Join(root, "my_app", "__init__.py"), "")
	bench := filepath.Join(root, ".weg", "bench")
	write(t, filepath.Join(bench, "env", "bin", "python"), "")
	write(t, filepath.Join(bench, "sites", "my-app.localhost", "site_config.json"), `{"allow_tests": true}`)
	return root
}

// harness is a test command with faked streams, runner and services.
type harness struct {
	fake   *run.Fake
	out    *bytes.Buffer
	errOut *bytes.Buffer
	// started counts the database starts, stopped the restores.
	started, stopped int
}

func (h *harness) run(t *testing.T, code int, args ...string) error {
	t.Helper()
	// The command installs the Frappe helper in the user cache: under
	// XDG_CACHE_HOME on Linux, under HOME on macOS.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	ios, _, out, errOut := iostreams.Test()
	h.out, h.errOut = out, errOut
	h.fake = &run.Fake{}
	h.fake.Register(".", "", code)
	f := &cmdutil.Factory{
		IOStreams: ios, Runner: h.fake, Getenv: func(string) string { return "" },
		Chatter: func() cmdutil.Chatter { return cmdutil.Chatter{} },
	}
	cmd := NewCmdTest(f, func(o *TestOptions) error {
		o.startDB = func(context.Context, env.Bench, io.Writer) (func(), error) {
			h.started++
			return func() { h.stopped++ }, nil
		}
		return runTest(context.Background(), o)
	})
	cmd.SetArgs(args)
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	return cmd.Execute()
}

// argv returns the bench_helper arguments of the one run.
func (h *harness) argv(t *testing.T) []string {
	t.Helper()
	calls := h.fake.Calls()
	if len(calls) != 1 {
		t.Fatalf("calls: %d", len(calls))
	}
	c := calls[0]
	if !c.Foreground {
		t.Error("not run in the foreground")
	}
	for _, kv := range c.Env {
		if v, ok := strings.CutPrefix(kv, "WEG_FRAPPE_ARGV="); ok {
			var argv []string
			if err := json.Unmarshal([]byte(v), &argv); err != nil {
				t.Fatal(err)
			}
			return argv[1:]
		}
	}
	t.Fatal("no WEG_FRAPPE_ARGV")
	return nil
}

func TestAppLayoutTestsTheOwnApp(t *testing.T) {
	root := newAppLayout(t)
	t.Chdir(filepath.Join(root, "my_app"))
	h := &harness{}
	err := h.run(t, 0, "--module", "my_app.tests", "--test", "a", "--test", "b", "--failfast", "--coverage")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"frappe", "--site", "my-app.localhost", "run-tests", "--app", "my_app",
		"--module", "my_app.tests", "--test", "a", "--test", "b", "--failfast", "--coverage",
	}
	if got := h.argv(t); !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
	if h.out.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", h.out)
	}
	if h.started != 1 || h.stopped != 1 {
		t.Errorf("databases started %d, stopped %d", h.started, h.stopped)
	}
	if strings.Contains(h.errOut.String(), "allow_tests") {
		t.Errorf("a truthy allow_tests was rewritten: %s", h.errOut)
	}
}

func TestExitStatusPassesThroughAndServicesStop(t *testing.T) {
	t.Chdir(newAppLayout(t))
	h := &harness{}
	err := h.run(t, 5)
	if errs.ExitCode(err) != 5 {
		t.Fatalf("err = %v, want exit 5", err)
	}
	if h.stopped != 1 {
		t.Errorf("databases stopped %d times after a failed run", h.stopped)
	}
}

// Frappe 15's run-tests exits 0 after a failed test unless CI is set, so
// the launch sets it last, over whatever the caller exported.
func TestRunTestsGetsCISoFrappe15ExitsWithTheResult(t *testing.T) {
	t.Setenv("CI", "")
	t.Chdir(newBenchLayout(t, `{"allow_tests": 1}`))
	h := &harness{}
	if err := h.run(t, 0, "--app", "my_app"); err != nil {
		t.Fatal(err)
	}
	calls := h.fake.Calls()
	if len(calls) != 1 {
		t.Fatalf("calls: %d", len(calls))
	}
	ci := "unset"
	for _, kv := range calls[0].Env {
		if v, ok := strings.CutPrefix(kv, "CI="); ok {
			ci = v
		}
	}
	if ci != "1" {
		t.Errorf("CI in the run-tests launch = %q, want 1", ci)
	}
}

func TestBenchLayoutPicksTheAppHoldingTheCwd(t *testing.T) {
	root := newBenchLayout(t, `{"db_name": "x"}`)
	t.Chdir(filepath.Join(root, "apps", "my-app", "my_app"))
	h := &harness{}
	if err := h.run(t, 0, "--", "--skip-before-tests"); err != nil {
		t.Fatal(err)
	}
	want := []string{"frappe", "--site", "one.localhost", "run-tests", "--app", "my_app", "--skip-before-tests"}
	if got := h.argv(t); !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
	if !strings.Contains(h.errOut.String(), "Set allow_tests = 1") {
		t.Errorf("no allow_tests note: %q", h.errOut)
	}
	raw, err := os.ReadFile(filepath.Join(root, "sites", "one.localhost", "site_config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err = json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg["allow_tests"] != float64(1) || cfg["db_name"] != "x" {
		t.Errorf("site_config.json = %s", raw)
	}
}

func TestBenchLayoutWithoutAnAppIsAUsageError(t *testing.T) {
	t.Chdir(newBenchLayout(t, "{}"))
	h := &harness{}
	err := h.run(t, 0)
	if errs.ExitCode(err) != errs.ExitUsage || !strings.Contains(err.Error(), "frappe, my-app") {
		t.Fatalf("err = %v", err)
	}
	if len(h.fake.Calls()) != 0 || h.started != 0 {
		t.Error("ran something without an app")
	}
}

func TestAppFlagMustNameABenchApp(t *testing.T) {
	t.Chdir(newBenchLayout(t, "{}"))
	h := &harness{}
	if err := h.run(t, 0, "--app", "my_app"); err != nil {
		t.Fatal(err)
	}
	if got := h.argv(t); !slices.Contains(got, "my_app") {
		t.Errorf("argv = %q", got)
	}
	err := h.run(t, 0, "--app", "hrms")
	if errs.ExitCode(err) != errs.ExitUsage || !strings.Contains(err.Error(), "no app hrms") {
		t.Fatalf("err = %v", err)
	}
}

func TestArgumentsNeedTheDash(t *testing.T) {
	t.Chdir(newAppLayout(t))
	h := &harness{}
	err := h.run(t, 0, "my_app.tests")
	if errs.ExitCode(err) != errs.ExitUsage || !strings.Contains(err.Error(), "after --") {
		t.Fatalf("err = %v", err)
	}
}

func TestJSONReportsTheOutcome(t *testing.T) {
	t.Chdir(newAppLayout(t))
	for _, tt := range []struct {
		code   int
		passed bool
	}{{0, true}, {1, false}} {
		h := &harness{}
		err := h.run(t, tt.code, "--json")
		if errs.ExitCode(err) != tt.code {
			t.Fatalf("exit %d: err = %v", tt.code, err)
		}
		var res TestResult
		if err = json.Unmarshal(h.out.Bytes(), &res); err != nil {
			t.Fatalf("stdout %q: %v", h.out, err)
		}
		want := TestResult{App: "my_app", Site: "my-app.localhost", Frappe: "16", ExitCode: tt.code, Passed: tt.passed}
		if res != want {
			t.Errorf("result = %+v, want %+v", res, want)
		}
	}
}

func TestNoBenchEnvironmentPointsAtSync(t *testing.T) {
	root := newAppLayout(t)
	if err := os.Remove(filepath.Join(root, ".weg", "bench", "env", "bin", "python")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	h := &harness{}
	err := h.run(t, 0)
	var e *errs.Error
	if err == nil || !strings.Contains(err.Error(), "no bench environment") {
		t.Fatalf("err = %v", err)
	}
	if !errors.As(err, &e) || e.Hint != "weg sync" {
		t.Errorf("hint = %+v", e)
	}
}

func TestTruthyFollowsPython(t *testing.T) {
	for v, want := range map[string]bool{
		`null`: false, `false`: false, `0`: false, `""`: false, `[]`: false, `{}`: false,
		`true`: true, `1`: true, `"0"`: true, `[0]`: true, `{"a": 1}`: true,
	} {
		var x any
		if err := json.Unmarshal([]byte(v), &x); err != nil {
			t.Fatal(err)
		}
		if truthy(x) != want {
			t.Errorf("truthy(%s) = %v, want %v", v, !want, want)
		}
	}
}
