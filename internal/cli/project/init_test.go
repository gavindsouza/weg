package project

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/toolchain"
)

// benchFixture is the traditional bench of acceptance/testdata/script/init.txtar.
var benchFixture = map[string]string{
	"apps/frappe/frappe/__init__.py":         "__version__ = \"15.0.0\"\n",
	"sites/site1.localhost/site_config.json": "{\"db_name\": \"site1\"}\n",
	"sites/assets/.keep":                     "",
}

// legacyPyproject is the [tool.weg] an older weg wrote.
const legacyPyproject = `[project]
name = "my-app"
version = "0.0.1"

[tool.weg.compatibility]
frappe = ["15", "16"]
databases = ["mariadb"]

[tool.weg.dev]
frappe = "15"
database = "mariadb"
`

// legacyApp is an app repository whose pyproject.toml an older weg wrote.
var legacyApp = map[string]string{
	"pyproject.toml":     legacyPyproject,
	"my_app/hooks.py":    "app_name = \"my_app\"\n",
	"my_app/__init__.py": "",
}

// freshApp is an app repository weg has never seen.
var freshApp = map[string]string{
	"pyproject.toml":     "[project]\nname = \"my-app\"\nversion = \"0.0.1\"\n",
	"my_app/hooks.py":    "app_name = \"my_app\"\n",
	"my_app/__init__.py": "",
	".gitignore":         "*.pyc\n/.weg/run/",
}

// oldLayout is legacyApp with an older weg's bench directly in .weg/.
func oldLayout() map[string]string {
	files := maps.Clone(legacyApp)
	files[".weg/weg.toml"] = "[frappe]\nversion = \"15\"\n"
	files[".weg/apps/frappe/frappe/__init__.py"] = "__version__ = \"15.0.0\"\n"
	files[".weg/sites/assets/.keep"] = ""
	return files
}

// writeTree writes files below dir.
func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// snapshot reads every file below dir, by its relative path.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, name := range tree(t, dir) {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		out[name] = string(data)
	}
	return out
}

// requireUnchanged fails when dir no longer holds exactly before.
func requireUnchanged(t *testing.T, dir string, before map[string]string) {
	t.Helper()
	if after := snapshot(t, dir); !maps.Equal(after, before) {
		t.Errorf("the directory changed:\nbefore %v\nafter  %v", slices.Sorted(maps.Keys(before)),
			slices.Sorted(maps.Keys(after)))
	}
}

// runInit executes init with args on a machine with the tools in found and
// returns its error, with stdout and stderr.
func (fx *fixture) runInit(t *testing.T, args []string, found ...toolchain.Tool) (string, string, error) {
	t.Helper()
	ios := fx.f.IOStreams
	var cmd *cobra.Command
	cmd = NewCmdInit(fx.f, func(o *InitOptions) error {
		o.toolEnv = fx.toolEnv(found...)
		o.setenv = func(k, v string) error { fx.setenv[k] = v; return nil }
		return runInitCmd(cmd, o)
	})
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetArgs(args)
	err := cmd.Execute()
	out, _ := ios.Out.(interface{ String() string })
	errOut, _ := ios.ErrOut.(interface{ String() string })
	return out.String(), errOut.String(), err
}

// initOut is InitResult as a script reads it, with the layout by name.
type initOut struct {
	Path        string `json:"path"`
	Layout      string `json:"layout"`
	Adopted     string `json:"adopted"`
	Frappe      int    `json:"frappe"`
	Synced      bool   `json:"synced"`
	MovedTo     string `json:"moved_to"`
	LegacyState string `json:"legacy_state"`
}

// initJSON runs init with --json added and decodes its result.
func (fx *fixture) initJSON(t *testing.T, args ...string) (initOut, string) {
	t.Helper()
	stdout, stderr, err := fx.runInit(t, append(args, "--json"))
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	var res initOut
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("stdout %q is not the JSON result: %v", stdout, err)
	}
	return res, stderr
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func requireContains(t *testing.T, what, s string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(s, w) {
			t.Errorf("%s lacks %q:\n%s", what, w, s)
		}
	}
}

func absDir(t *testing.T, name string) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(filepath.Join(wd, name))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestInitFlags(t *testing.T) {
	fx := newFixture(t)
	var got *InitOptions
	cmd := NewCmdInit(fx.f, func(o *InitOptions) error { got = o; return nil })
	cmd.SetArgs([]string{
		"shop", "--app", "--frappe", "15", "--site", "shop.localhost", "--no-sync", "-y", "--jq", ".path",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if got.Dir != "shop" || !got.App || got.Bench || got.Frappe != 15 || got.Site != "shop.localhost" ||
		!got.NoSync || !got.Yes || got.Output.JQ != ".path" {
		t.Errorf("options %+v", got)
	}
	if !got.given["frappe"] || !got.given["site"] || got.given["bench"] {
		t.Errorf("given %v", got.given)
	}

	cmd = NewCmdInit(fx.f, func(o *InitOptions) error { got = o; return nil })
	cmd.SetArgs(nil)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if got.Dir != "." {
		t.Errorf("dir %q without an argument, want .", got.Dir)
	}
}

func TestInitRefusesAppWithBenchAndTwoDirs(t *testing.T) {
	for _, args := range [][]string{{"--app", "--bench"}, {"a", "b"}} {
		fx := newFixture(t)
		cmd := NewCmdInit(fx.f, func(*InitOptions) error { return nil })
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		cmd.SetArgs(args)
		if err := cmd.Execute(); err == nil {
			t.Errorf("init accepted %q", args)
		}
	}
}

// Case 1: an older weg's bench directly in .weg/ moves to .weg/old under
// --yes, and the app is adopted with the older weg's Frappe major.
func TestInitOldLayoutMovesToWegOld(t *testing.T) {
	fx := newFixture(t)
	writeTree(t, "app", oldLayout())
	res, stderr := fx.initJSON(t, "app", "--yes", "--no-sync")
	dir := absDir(t, "app")
	want := initOut{
		Path: dir, Layout: "app", Adopted: AdoptedOldLayout, Frappe: 15,
		MovedTo: filepath.Join(dir, ".weg", "old"),
	}
	if res != want {
		t.Errorf("result %+v, want %+v", res, want)
	}
	got := tree(t, "app")
	for _, name := range []string{
		".weg/old/weg.toml", ".weg/old/apps/frappe/frappe/__init__.py", ".weg/old/sites/assets/.keep",
	} {
		if !slices.Contains(got, name) {
			t.Errorf("%s is missing; the tree holds %v", name, got)
		}
	}
	if slices.Contains(got, ".weg/weg.toml") {
		t.Error(".weg/weg.toml is still there")
	}
	if _, err := os.Lstat(filepath.Join("app", ".weg-old")); !errors.Is(err, fs.ErrNotExist) {
		t.Error(".weg-old is left behind")
	}
	py := readFile(t, filepath.Join("app", "pyproject.toml"))
	requireContains(t, "pyproject.toml", py, `version = "15"`, "[tool.weg.apps.my_app]", `name = "my-app.localhost"`)
	if strings.Contains(py, "[tool.weg.dev]") {
		t.Errorf("pyproject.toml keeps the older weg's tables:\n%s", py)
	}
	requireContains(t, "stderr", stderr, "-[tool.weg.dev]", ".weg/old")
}

func TestInitOldLayoutOffATerminalWithoutYesChangesNothing(t *testing.T) {
	fx := newFixture(t)
	writeTree(t, "app", oldLayout())
	before := snapshot(t, "app")
	_, _, err := fx.runInit(t, []string{"app", "--no-sync"})
	requireExit(t, err, errs.ExitRefused)
	requireContains(t, "the error", err.Error(), "--yes")
	requireUnchanged(t, "app", before)
}

func TestInitOldLayoutDeclinedOnATerminalChangesNothing(t *testing.T) {
	fx := newFixture(t)
	writeTree(t, "app", oldLayout())
	before := snapshot(t, "app")
	fx.terminal("n\n")
	_, stderr, err := fx.runInit(t, []string{"app", "--no-sync"})
	requireExit(t, err, errs.ExitRefused)
	requireContains(t, "stderr", stderr, "Move the older weg's")
	requireContains(t, "the error", err.Error(), "--yes")
	requireUnchanged(t, "app", before)
}

// A move that stopped after .weg became .weg-old starts again at its
// second step.
func TestInitOldLayoutResumesAStoppedMove(t *testing.T) {
	fx := newFixture(t)
	files := map[string]string{}
	for name, data := range oldLayout() {
		files[strings.Replace(name, ".weg/", ".weg-old/", 1)] = data
	}
	writeTree(t, "app", files)
	res, _ := fx.initJSON(t, "app", "--yes", "--no-sync")
	if res.Adopted != AdoptedOldLayout || res.MovedTo != filepath.Join(absDir(t, "app"), ".weg", "old") {
		t.Errorf("result %+v", res)
	}
	got := tree(t, "app")
	if !slices.Contains(got, ".weg/old/weg.toml") || slices.ContainsFunc(got, func(s string) bool {
		return strings.HasPrefix(s, ".weg-old/")
	}) {
		t.Errorf("tree %v, want .weg-old moved to .weg/old", got)
	}
}

func TestInitOldLayoutRefusesAnExistingWegOld(t *testing.T) {
	fx := newFixture(t)
	files := oldLayout()
	files[".weg/old/notes.txt"] = "mine\n"
	writeTree(t, "app", files)
	before := snapshot(t, "app")
	_, _, err := fx.runInit(t, []string{"app", "--yes", "--no-sync"})
	requireExit(t, err, errs.ExitUsage)
	requireContains(t, "the error", err.Error(), filepath.Join(absDir(t, "app"), ".weg", "old"))
	requireUnchanged(t, "app", before)
}

// Case 2: a weg project is synced as it is.
func TestInitExistingProject(t *testing.T) {
	for _, c := range []struct {
		name   string
		files  map[string]string
		layout string
		frappe int
	}{
		{"bench", map[string]string{
			"weg.toml": "[frappe]\nversion = \"15\"\n\n[apps.frappe]\n" +
				"url = \"https://github.com/frappe/frappe\"\nbranch = \"version-15\"\n",
		}, "bench", 15},
		{"app", map[string]string{
			"pyproject.toml":  "[project]\nname = \"my-app\"\n\n[tool.weg.frappe]\nversion = \"16\"\n",
			"my_app/hooks.py": "app_name = \"my_app\"\n",
		}, "app", 16},
	} {
		t.Run(c.name, func(t *testing.T) {
			fx := newFixture(t)
			writeTree(t, "p", c.files)
			before := snapshot(t, "p")
			res, stderr := fx.initJSON(t, "p", "--no-sync")
			if res.Adopted != AdoptedExisting || res.Layout != c.layout || res.Frappe != c.frappe ||
				res.LegacyState != "" || res.MovedTo != "" {
				t.Errorf("result %+v", res)
			}
			requireContains(t, "stderr", stderr, "already initialised")
			requireUnchanged(t, "p", before)
		})
	}
}

func TestInitExistingProjectSetsALegacyStateFileAside(t *testing.T) {
	fx := newFixture(t)
	writeTree(t, "p", map[string]string{
		"weg.toml":        "[frappe]\nversion = \"15\"\n",
		".weg/state.json": `{"version": "1", "apps": {}}`,
	})
	res, stderr := fx.initJSON(t, "p", "--no-sync")
	want := filepath.Join(absDir(t, "p"), ".weg", "state.legacy.json")
	if res.LegacyState != want || res.Adopted != AdoptedExisting {
		t.Errorf("result %+v, want legacy_state %s", res, want)
	}
	if got := tree(t, "p"); !slices.Equal(got, []string{".weg/state.legacy.json", "weg.toml"}) {
		t.Errorf("tree %v", got)
	}
	requireContains(t, "stderr", stderr, "state.legacy.json")
}

func TestInitExistingProjectRefusesConfigFlags(t *testing.T) {
	fx := newFixture(t)
	writeTree(t, "p", map[string]string{"weg.toml": "[frappe]\nversion = \"15\"\n"})
	for _, args := range [][]string{{"p", "--frappe", "16"}, {"p", "--site", "x.localhost"}, {"p", "--app"}} {
		_, _, err := fx.runInit(t, append(args, "--no-sync"))
		requireExit(t, err, errs.ExitUsage)
	}
}

// Case 3: an app repository gains [tool.weg] and the anchored ignore lines.
func TestInitAdoptsAnApp(t *testing.T) {
	fx := newFixture(t)
	writeTree(t, "app", freshApp)
	if err := os.Chmod(filepath.Join("app", "pyproject.toml"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, stderr := fx.initJSON(t, "app", "--no-sync")
	if res.Adopted != AdoptedApp || res.Layout != "app" || res.Frappe != 16 || res.Synced {
		t.Errorf("result %+v", res)
	}
	py := readFile(t, filepath.Join("app", "pyproject.toml"))
	if !strings.HasPrefix(py, freshApp["pyproject.toml"]) {
		t.Errorf("pyproject.toml lost its own content:\n%s", py)
	}
	requireContains(t, "pyproject.toml", py, "[tool.weg.frappe]", `version = "16"`, `path = "."`)
	if info, err := os.Stat(filepath.Join("app", "pyproject.toml")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("pyproject.toml mode %v (%v), want 0600 kept", info.Mode(), err)
	}
	ignore := readFile(t, filepath.Join("app", ".gitignore"))
	want := "*.pyc\n/.weg/run/\n/.weg/bench/\n/.weg/state.json\n/.weg/backups/\n/.weg/test/\n"
	if ignore != want {
		t.Errorf(".gitignore %q, want %q", ignore, want)
	}
	if strings.Contains(stderr, "---") {
		t.Errorf("stderr shows a diff for a file that had no [tool.weg]:\n%s", stderr)
	}
	requireContains(t, "stderr", stderr, "Added [tool.weg]", "weg sync")
}

func TestInitAppCreatesTheGitignore(t *testing.T) {
	fx := newFixture(t)
	files := maps.Clone(freshApp)
	delete(files, ".gitignore")
	writeTree(t, "app", files)
	fx.initJSON(t, "app", "--no-sync")
	if got := readFile(t, filepath.Join("app", ".gitignore")); !strings.HasPrefix(got, "/.weg/bench/\n") ||
		strings.Count(got, "\n") != 5 {
		t.Errorf(".gitignore %q, want the five anchored lines", got)
	}
}

func TestInitAppFrappeFromTheCIMatrix(t *testing.T) {
	fx := newFixture(t)
	files := maps.Clone(freshApp)
	files[".github/workflows/ci.yml"] = "jobs:\n  test:\n    strategy:\n      matrix:\n" +
		"        frappe_version: [version-15, develop]\n"
	writeTree(t, "app", files)
	if res, _ := fx.initJSON(t, "app", "--no-sync"); res.Frappe != 15 {
		t.Errorf("frappe %d, want 15 from the CI matrix", res.Frappe)
	}
}

func TestInitAppFrappeFlagWins(t *testing.T) {
	fx := newFixture(t)
	writeTree(t, "app", legacyApp)
	res, _ := fx.initJSON(t, "app", "--no-sync", "--yes", "--frappe", "16", "--site", "shop.localhost")
	if res.Frappe != 16 {
		t.Errorf("frappe %d, want 16 from --frappe over the legacy 15", res.Frappe)
	}
	requireContains(t, "pyproject.toml", readFile(t, filepath.Join("app", "pyproject.toml")),
		`version = "16"`, `name = "shop.localhost"`)
}

func TestInitAppAsksForFrappeOnATerminal(t *testing.T) {
	fx := newFixture(t)
	writeTree(t, "app", freshApp)
	fx.terminal("15\n")
	_, stderr, err := fx.runInit(t, []string{"app", "--no-sync"})
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	requireContains(t, "stderr", stderr, "Frappe version (15, 16) (16)")
	requireContains(t, "pyproject.toml", readFile(t, filepath.Join("app", "pyproject.toml")), `version = "15"`)
}

// A [tool.weg] an older weg wrote is replaced only after the diff, and off
// a terminal without --yes init exits 3 and leaves pyproject.toml as it
// was.
func TestInitLegacyPyprojectOffATerminalChangesNothing(t *testing.T) {
	fx := newFixture(t)
	writeTree(t, "app", legacyApp)
	before := snapshot(t, "app")
	_, stderr, err := fx.runInit(t, []string{"app", "--no-sync"})
	requireExit(t, err, errs.ExitRefused)
	requireContains(t, "stderr", stderr, "--- pyproject.toml", "-[tool.weg.dev]", "+[tool.weg.frappe]")
	requireContains(t, "the error", err.Error(), "--yes")
	requireUnchanged(t, "app", before)
}

func TestInitLegacyPyprojectOnATerminal(t *testing.T) {
	for _, c := range []struct {
		answer   string
		replaced bool
	}{{"y\n", true}, {"\n", false}} {
		t.Run(strings.TrimSpace(c.answer), func(t *testing.T) {
			fx := newFixture(t)
			writeTree(t, "app", legacyApp)
			before := snapshot(t, "app")
			fx.terminal(c.answer)
			_, stderr, err := fx.runInit(t, []string{"app", "--no-sync"})
			diff, question := strings.Index(stderr, "-[tool.weg.dev]"), strings.Index(stderr, "Replace [tool.weg]")
			if diff < 0 || question < diff {
				t.Errorf("stderr does not show the diff before the question:\n%s", stderr)
			}
			if !c.replaced {
				requireExit(t, err, errs.ExitRefused)
				requireUnchanged(t, "app", before)
				return
			}
			if err != nil {
				t.Fatalf("%v\n%s", err, stderr)
			}
			requireContains(t, "pyproject.toml", readFile(t, filepath.Join("app", "pyproject.toml")),
				"[tool.weg.frappe]", `version = "15"`)
		})
	}
}

func TestInitAppRefusesAPyprojectWithoutAModule(t *testing.T) {
	fx := newFixture(t)
	writeTree(t, "app", map[string]string{"pyproject.toml": "[project]\nname = \"x\"\n"})
	_, _, err := fx.runInit(t, []string{"app", "--app", "--no-sync"})
	requireExit(t, err, errs.ExitUsage)
	requireContains(t, "the error", err.Error(), "hooks.py")
}

// Case 4: a bench gains weg.toml naming its sites.
func TestInitAdoptsABench(t *testing.T) {
	fx := newFixture(t)
	writeTree(t, "bench", benchFixture)
	res, stderr := fx.initJSON(t, "bench", "--no-sync")
	if res.Adopted != AdoptedBench || res.Layout != "bench" || res.Frappe != 15 {
		t.Errorf("result %+v", res)
	}
	toml := readFile(t, filepath.Join("bench", "weg.toml"))
	requireContains(t, "weg.toml", toml, `version = "15"`, "[apps.frappe]", `name = "site1.localhost"`)
	if strings.Contains(toml, "default = true") {
		t.Errorf("weg.toml makes a site default though the bench names none:\n%s", toml)
	}
	requireContains(t, ".gitignore", readFile(t, filepath.Join("bench", ".gitignore")), "/apps/\n", "/sites/\n")
	requireContains(t, "stderr", stderr, "weg.toml")
}

func TestInitBenchSiteBecomesTheDefault(t *testing.T) {
	fx := newFixture(t)
	writeTree(t, "bench", benchFixture)
	fx.initJSON(t, "bench", "--no-sync", "--site", "shop.localhost", "--frappe", "16")
	toml := readFile(t, filepath.Join("bench", "weg.toml"))
	requireContains(t, "weg.toml", toml, `version = "16"`, "name = \"site1.localhost\"\n\n",
		"name = \"shop.localhost\"\ndefault = true")
}

// Case 5: nothing to adopt.
func TestInitNothingToAdopt(t *testing.T) {
	fx := newFixture(t)
	if err := os.Mkdir("empty", 0o755); err != nil {
		t.Fatal(err)
	}
	_, _, err := fx.runInit(t, []string{"empty", "--no-sync"})
	requireExit(t, err, errs.ExitUsage)
	requireContains(t, "the error", err.Error(), "nothing to adopt in", "weg new")
	if got := tree(t, "empty"); len(got) != 0 {
		t.Errorf("init wrote %v", got)
	}
}

func TestInitRefusesAMissingDirectoryAndBadFrappe(t *testing.T) {
	fx := newFixture(t)
	writeTree(t, "app", freshApp)
	for _, args := range [][]string{{"missing"}, {"app", "--frappe", "14"}, {"app", "--site", ""}} {
		_, _, err := fx.runInit(t, append(args, "--no-sync"))
		requireExit(t, err, errs.ExitUsage)
	}
}

// The toolchain is checked before anything is written.
func TestInitWithoutDevboxOffATerminalChangesNothing(t *testing.T) {
	fx := newFixture(t)
	writeTree(t, "app", freshApp)
	before := snapshot(t, "app")
	_, _, err := fx.runInit(t, []string{"app"}, toolchain.Nix, toolchain.UV)
	requireExit(t, err, errs.ExitRefused)
	requireContains(t, "the error", err.Error(), "devbox", "--yes")
	requireUnchanged(t, "app", before)
}

func TestInitStdoutIsEmptyWithoutJSON(t *testing.T) {
	fx := newFixture(t)
	writeTree(t, "bench", benchFixture)
	stdout, stderr, err := fx.runInit(t, []string{"bench", "--no-sync"})
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if stdout != "" {
		t.Errorf("stdout %q, want nothing without --json", stdout)
	}
}

func TestInitJSONKeys(t *testing.T) {
	fx := newFixture(t)
	writeTree(t, "bench", benchFixture)
	stdout, stderr, err := fx.runInit(t, []string{"bench", "--no-sync", "--json"})
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	want := []string{"adopted", "frappe", "layout", "path", "synced"}
	if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, want) {
		t.Errorf("keys %v, want %v", keys, want)
	}
}

func TestInitHelpListsEveryFlagAndExitCode(t *testing.T) {
	cmd := NewCmdInit(newFixture(t).f, nil)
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
	for _, placeholder := range []string{"{versions}", "{oldest}"} {
		if strings.Contains(cmd.Long, placeholder) {
			t.Errorf("the help keeps %s:\n%s", placeholder, cmd.Long)
		}
	}
}

func TestInitRefusesWhenTheLegacyStateTargetExists(t *testing.T) {
	fx := newFixture(t)
	writeTree(t, "p", map[string]string{
		"weg.toml":               "[frappe]\nversion = \"15\"\n",
		".weg/state.json":        `{"version": "1"}`,
		".weg/state.legacy.json": `{"version": "1"}`,
	})
	before := snapshot(t, "p")
	_, _, err := fx.runInit(t, []string{"p", "--no-sync"})
	requireExit(t, err, errs.ExitUsage)
	requireContains(t, "the error", err.Error(), "state.legacy.json already exists")
	requireUnchanged(t, "p", before)
}
