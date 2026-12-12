package project

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/toolchain"
)

// fixture is a Factory with buffer streams and a fake runner that answers
// git's user settings, in a fresh working directory.
type fixture struct {
	f      *cmdutil.Factory
	runner *run.Fake
	home   string
	setenv map[string]string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	t.Chdir(t.TempDir())
	ios, _, _, _ := iostreams.Test()
	runner := &run.Fake{}
	runner.Register(`^git config --get user\.name$`, "Ada Lovelace\n", 0)
	runner.Register(`^git config --get user\.email$`, "ada@example.com\n", 0)
	runner.Register(`--version$`, "uv 0.13.10 (abc 2026-11-24)\n", 0)
	runner.Register(` version$`, "0.16.0\n", 0)
	return &fixture{
		f:      &cmdutil.Factory{IOStreams: ios, Runner: runner},
		runner: runner, home: t.TempDir(), setenv: map[string]string{},
	}
}

// terminal makes the streams a terminal that answers with input.
func (fx *fixture) terminal(input string) {
	ios := fx.f.IOStreams
	ios.SetStdinTTY(true)
	ios.SetStdoutTTY(true)
	ios.SetStderrTTY(true)
	ios.In = strings.NewReader(input)
}

// toolEnv is a machine on which exactly the tools in found are on PATH.
func (fx *fixture) toolEnv(found ...toolchain.Tool) toolchain.Env {
	return toolchain.Env{
		Getenv: func(k string) string {
			switch k {
			case "HOME":
				return fx.home
			case "PATH":
				return "/usr/bin"
			}
			return ""
		},
		LookPath: func(name string) (string, error) {
			if slices.Contains(found, toolchain.Tool(name)) {
				return "/usr/bin/" + name, nil
			}
			return "", errors.New("not found")
		},
		Stat:   func(string) (fs.FileInfo, error) { return nil, fs.ErrNotExist },
		GOOS:   "linux",
		GOARCH: "amd64",
	}
}

// run executes new with args on a machine with the tools in found and
// returns its error, with stdout and stderr.
func (fx *fixture) run(t *testing.T, args []string, found ...toolchain.Tool) (string, string, error) {
	t.Helper()
	ios := fx.f.IOStreams
	var cmd *cobra.Command
	cmd = NewCmdNew(fx.f, func(o *NewOptions) error {
		o.toolEnv = fx.toolEnv(found...)
		o.setenv = func(k, v string) error { fx.setenv[k] = v; return nil }
		return runNewCmd(cmd, o)
	})
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetArgs(args)
	err := cmd.Execute()
	out, _ := ios.Out.(interface{ String() string })
	errOut, _ := ios.ErrOut.(interface{ String() string })
	return out.String(), errOut.String(), err
}

// tree lists the files below dir, relative and with forward slashes.
func tree(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(files)
	return files
}

func TestNewFlags(t *testing.T) {
	fx := newFixture(t)
	var got *NewOptions
	cmd := NewCmdNew(fx.f, func(o *NewOptions) error { got = o; return nil })
	cmd.SetArgs([]string{
		"my-app", "--frappe", "15", "--title", "Shop", "--author", "Ada", "--email", "ada@example.com",
		"--license", "AGPL-3.0", "--site", "shop.localhost", "--no-sync", "--no-ci", "-y", "--jq", ".path",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	type values struct {
		Name, Title, Author, Email, License, Site, JQ string
		Frappe                                        int
		Bench, NoSync, NoCI, Yes                      bool
	}
	want := values{
		Name: "my-app", Frappe: 15, Title: "Shop", Author: "Ada", Email: "ada@example.com",
		License: "AGPL-3.0", Site: "shop.localhost", NoSync: true, NoCI: true, Yes: true, JQ: ".path",
	}
	have := values{
		Name: got.Name, Title: got.Title, Author: got.Author, Email: got.Email, License: got.License,
		Site: got.Site, JQ: got.Output.JQ, Frappe: got.Frappe, Bench: got.Bench, NoSync: got.NoSync,
		NoCI: got.NoCI, Yes: got.Yes,
	}
	if have != want {
		t.Errorf("options %+v, want %+v", have, want)
	}
	for _, name := range []string{"frappe", "title", "license", "yes"} {
		if !got.given[name] {
			t.Errorf("--%s is not recorded as given", name)
		}
	}
	if got.given["bench"] {
		t.Error("--bench is recorded as given")
	}
}

func TestNewDefaults(t *testing.T) {
	fx := newFixture(t)
	var got *NewOptions
	cmd := NewCmdNew(fx.f, func(o *NewOptions) error { got = o; return nil })
	cmd.SetArgs([]string{"shop", "--bench"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !got.Bench || got.License != "MIT" || got.Frappe != 0 || got.Yes || got.NoSync {
		t.Errorf("options %+v: want --bench and the defaults", got)
	}
}

func TestNewTakesOneName(t *testing.T) {
	for _, args := range [][]string{{}, {"a", "b"}} {
		fx := newFixture(t)
		cmd := NewCmdNew(fx.f, func(*NewOptions) error { return nil })
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		cmd.SetArgs(args)
		if err := cmd.Execute(); err == nil {
			t.Errorf("new accepted %q", args)
		}
	}
}

var appFiles = []string{
	".github/workflows/ci.yml",
	".gitignore",
	"README.md",
	"my_app/__init__.py",
	"my_app/hooks.py",
	"my_app/modules.txt",
	"my_app/my_app/__init__.py",
	"my_app/patches.txt",
	"my_app/tests/__init__.py",
	"my_app/tests/test_my_app.py",
	"pyproject.toml",
}

func TestNewNoSyncWritesTheAppFiles(t *testing.T) {
	fx := newFixture(t)
	stdout, stderr, err := fx.run(t, []string{"my-app", "--no-sync"})
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if got := tree(t, "my-app"); !slices.Equal(got, appFiles) {
		t.Errorf("wrote %v, want %v", got, appFiles)
	}
	if stdout != "" {
		t.Errorf("stdout %q, want nothing without --json", stdout)
	}
	if !strings.Contains(stderr, "weg sync") {
		t.Errorf("stderr %q does not name weg sync", stderr)
	}
	py, err := os.ReadFile(filepath.Join("my-app", "pyproject.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`name = "Ada Lovelace", email = "ada@example.com"`,
		`version = "16"`,
		`name = "my-app.localhost"`,
	} {
		if !strings.Contains(string(py), want) {
			t.Errorf("pyproject.toml lacks %s:\n%s", want, py)
		}
	}
	for _, c := range fx.runner.Calls() {
		if c.Name != "git" {
			t.Errorf("--no-sync ran %s %v", c.Name, c.Args)
		}
	}
}

func TestNewNoSyncNoCI(t *testing.T) {
	fx := newFixture(t)
	if _, stderr, err := fx.run(t, []string{"my-app", "--no-sync", "--no-ci"}); err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if got := tree(t, "my-app"); slices.Contains(got, ".github/workflows/ci.yml") || len(got) != len(appFiles)-1 {
		t.Errorf("wrote %v, want the app files without the CI workflow", got)
	}
}

func TestNewNoSyncWritesTheBenchFiles(t *testing.T) {
	fx := newFixture(t)
	if _, stderr, err := fx.run(t, []string{"shop", "--bench", "--no-sync", "--frappe", "15"}); err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if got, want := tree(t, "shop"), []string{".gitignore", "weg.toml"}; !slices.Equal(got, want) {
		t.Errorf("wrote %v, want %v", got, want)
	}
	toml, err := os.ReadFile(filepath.Join("shop", "weg.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`version = "15"`, `branch = "version-15"`, `name = "shop.localhost"`, "default = true"} {
		if !strings.Contains(string(toml), want) {
			t.Errorf("weg.toml lacks %s:\n%s", want, toml)
		}
	}
	if len(fx.runner.Calls()) != 0 {
		t.Errorf("a bench ran %v; it reads no git settings", fx.runner.Calls())
	}
}

func TestNewUsesAnExistingEmptyDirectory(t *testing.T) {
	fx := newFixture(t)
	if err := os.MkdirAll(filepath.Join("my-app", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := fx.run(t, []string{"my-app", "--no-sync"}); err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if got := tree(t, "my-app"); !slices.Equal(got, appFiles) {
		t.Errorf("wrote %v, want %v", got, appFiles)
	}
}

// requireExit fails unless err exits with code.
func requireExit(t *testing.T, err error, code int) {
	t.Helper()
	if got := errs.ExitCode(err); got != code {
		t.Fatalf("exit %d (%v), want %d", got, err, code)
	}
}

func TestNewRefusesAnExistingHooksPy(t *testing.T) {
	fx := newFixture(t)
	hooks := filepath.Join("my-app", "my_app", "hooks.py")
	if err := os.MkdirAll(filepath.Dir(hooks), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hooks, []byte("app_name = \"my_app\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := fx.run(t, []string{"my-app", "--no-sync"})
	requireExit(t, err, errs.ExitUsage)
	if !strings.Contains(err.Error(), "my_app/hooks.py") {
		t.Errorf("error %q does not name hooks.py", err)
	}
	if got := tree(t, "my-app"); !slices.Equal(got, []string{"my_app/hooks.py"}) {
		t.Errorf("the directory holds %v; new wrote into it", got)
	}
}

func TestNewRefusesBadInputBeforeWriting(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		dir  string
	}{
		{"frappe 14", []string{"my-app", "--frappe", "14", "--no-sync"}, "my-app"},
		{"frappe 14 with sync", []string{"my-app", "--frappe", "14", "-y"}, "my-app"},
		{"frappe 0", []string{"my-app", "--frappe", "0", "--no-sync"}, "my-app"},
		{"digit name", []string{"1app", "--no-sync"}, "1app"},
		{"frappe name", []string{"frappe", "--no-sync"}, "frappe"},
		{"path name", []string{"../my-app", "--no-sync"}, "../my-app"},
		{"title with bench", []string{"shop", "--bench", "--title", "Shop", "--no-sync"}, "shop"},
		{"no-ci with bench", []string{"shop", "--bench", "--no-ci", "--no-sync"}, "shop"},
		{"empty site", []string{"my-app", "--site", "", "--no-sync"}, "my-app"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fx := newFixture(t)
			_, _, err := fx.run(t, c.args, toolchain.Nix, toolchain.Devbox, toolchain.UV)
			requireExit(t, err, errs.ExitUsage)
			if _, serr := os.Stat(c.dir); !errors.Is(serr, fs.ErrNotExist) {
				t.Errorf("%s exists after the refusal", c.dir)
			}
		})
	}
}

func TestNewRefusesAFile(t *testing.T) {
	fx := newFixture(t)
	if err := os.WriteFile("my-app", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := fx.run(t, []string{"my-app", "--no-sync"})
	requireExit(t, err, errs.ExitUsage)
}

func TestNewOffATerminalWithoutDevboxRefuses(t *testing.T) {
	fx := newFixture(t)
	_, _, err := fx.run(t, []string{"my-app"}, toolchain.Nix, toolchain.UV)
	requireExit(t, err, errs.ExitRefused)
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeMissingTool {
		t.Fatalf("error %v, want the code %s", err, errs.CodeMissingTool)
	}
	bin := filepath.Join(fx.home, ".local", "share", "weg", "tools", "bin")
	for _, want := range []string{bin, toolchain.ManualHint(toolchain.Devbox), "--yes", "nothing was written"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not say %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "uv yourself") {
		t.Errorf("error %q names uv, which is installed", err)
	}
	if _, serr := os.Stat("my-app"); !errors.Is(serr, fs.ErrNotExist) {
		t.Error("my-app exists after the refusal")
	}
	if _, serr := os.Stat(bin); !errors.Is(serr, fs.ErrNotExist) {
		t.Error("the tool directory exists after the refusal")
	}
	if len(fx.setenv) != 0 {
		t.Errorf("PATH changed: %v", fx.setenv)
	}
}

func TestNewDeclinedInstallRefuses(t *testing.T) {
	fx := newFixture(t)
	fx.terminal("\n\n\n\n\n\nno\n")
	_, stderr, err := fx.run(t, []string{"my-app"}, toolchain.Nix)
	requireExit(t, err, errs.ExitRefused)
	if !strings.Contains(stderr, "Install devbox and uv into ") {
		t.Errorf("stderr %q does not ask to install devbox and uv", stderr)
	}
	if !strings.Contains(err.Error(), "devbox and uv, which are not installed") {
		t.Errorf("error %q does not name both tools", err)
	}
	if _, serr := os.Stat("my-app"); !errors.Is(serr, fs.ErrNotExist) {
		t.Error("my-app exists after the refusal")
	}
}

func TestNewWithoutNixRefuses(t *testing.T) {
	fx := newFixture(t)
	_, _, err := fx.run(t, []string{"my-app", "--yes"}, toolchain.Devbox, toolchain.UV)
	requireExit(t, err, errs.ExitRefused)
	if !strings.Contains(err.Error(), toolchain.NixHint()) {
		t.Errorf("error %q does not carry the Nix install command", err)
	}
	if _, serr := os.Stat("my-app"); !errors.Is(serr, fs.ErrNotExist) {
		t.Error("my-app exists after the refusal")
	}
}

func TestNewAsksOnATerminal(t *testing.T) {
	fx := newFixture(t)
	// frappe, site, title, author, email, license
	fx.terminal("15\nshop.localhost\nShop\n\nbob@example.com\nAGPL-3.0\n")
	_, stderr, err := fx.run(t, []string{"my-app", "--no-sync"})
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	for _, q := range []string{
		"Frappe version (15, 16) (16)", "Site name (my-app.localhost)", "Author name (Ada Lovelace)",
	} {
		if !strings.Contains(stderr, q) {
			t.Errorf("stderr %q does not ask %q", stderr, q)
		}
	}
	py, err := os.ReadFile(filepath.Join("my-app", "pyproject.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`version = "15"`, `name = "shop.localhost"`, `name = "Ada Lovelace", email = "bob@example.com"`,
	} {
		if !strings.Contains(string(py), want) {
			t.Errorf("pyproject.toml lacks %s:\n%s", want, py)
		}
	}
	hooks, err := os.ReadFile(filepath.Join("my-app", "my_app", "hooks.py"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(hooks), `app_title = "Shop"`) || !strings.Contains(string(hooks), `"AGPL-3.0"`) {
		t.Errorf("hooks.py lacks the answers:\n%s", hooks)
	}
}

func TestNewYesAsksNothingOnATerminal(t *testing.T) {
	fx := newFixture(t)
	fx.terminal("")
	_, stderr, err := fx.run(t, []string{"my-app", "--no-sync", "--yes"})
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if strings.Contains(stderr, "?") || strings.Contains(stderr, "(16)") {
		t.Errorf("stderr %q asks a question under --yes", stderr)
	}
}

func TestNewJSONResult(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		want map[string]any
	}{
		{"app", []string{"my-app", "--no-sync", "--json"}, map[string]any{
			"layout": "app", "app": "my_app", "frappe": float64(16), "site": "my-app.localhost", "synced": false,
		}},
		{"bench", []string{"shop", "--bench", "--frappe", "15", "--no-sync", "--json"}, map[string]any{
			"layout": "bench", "frappe": float64(15), "site": "shop.localhost", "synced": false,
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fx := newFixture(t)
			stdout, stderr, err := fx.run(t, c.args)
			if err != nil {
				t.Fatalf("%v\n%s", err, stderr)
			}
			var got map[string]any
			if err := json.Unmarshal([]byte(stdout), &got); err != nil {
				t.Fatalf("stdout %q is not JSON: %v", stdout, err)
			}
			wd, _ := os.Getwd()
			c.want["path"] = filepath.Join(wd, c.args[0])
			if len(got) != len(c.want) {
				t.Errorf("keys %v, want %v", got, c.want)
			}
			for k, v := range c.want {
				if got[k] != v {
					t.Errorf("%s = %v, want %v", k, got[k], v)
				}
			}
		})
	}
}

func TestNewJSONError(t *testing.T) {
	fx := newFixture(t)
	stdout, stderr, err := fx.run(t, []string{"my-app", "--frappe", "14", "--json"})
	requireExit(t, err, errs.ExitUsage)
	if stdout != "" {
		t.Errorf("stdout %q, want nothing on a failure", stdout)
	}
	var payload errs.Payload
	if jerr := json.Unmarshal([]byte(stderr), &payload); jerr != nil || payload.Code != errs.CodeUnsupportedVersion {
		t.Errorf("stderr %q is not the JSON error with code %s", stderr, errs.CodeUnsupportedVersion)
	}
}

func TestPlanStreamsSendsOutToErrOut(t *testing.T) {
	ios, _, out, errOut := iostreams.Test()
	ios.SetStdoutTTY(true)
	ios.SetColorEnabled(true)
	c := planStreams(ios)
	if _, err := c.Out.Write([]byte("plan")); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 || errOut.String() != "plan" {
		t.Errorf("out %q, errOut %q: want the plan on errOut", out, errOut)
	}
	if c.ColorEnabled() || c.IsStdoutTTY() {
		t.Error("the copy keeps colour and the terminal from stdout, not stderr")
	}
	if ios.Out != out {
		t.Error("planStreams changed the original streams")
	}
}

func TestNewHelpListsEveryFlagAndExitCode(t *testing.T) {
	cmd := NewCmdNew(newFixture(t).f, nil)
	cmd.Flags().VisitAll(func(fl *pflag.Flag) {
		if !strings.Contains(cmd.Long, "--"+fl.Name+" ") {
			t.Errorf("the help does not list --%s", fl.Name)
		}
	})
	for _, code := range []string{"0 ", "1 ", "2 ", "3 ", "130 "} {
		if !strings.Contains(cmd.Long, "\n  "+code) {
			t.Errorf("the help does not list exit code %s", code)
		}
	}
	for _, placeholder := range []string{"{versions}", "{newest}", "{oldest}"} {
		if strings.Contains(cmd.Long, placeholder) {
			t.Errorf("the help keeps %s:\n%s", placeholder, cmd.Long)
		}
	}
}
