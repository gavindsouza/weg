package env

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/run"
)

// changeToml asks for Frappe 16 on a bench of frappe and erpnext, both
// cloned from local upstreams.
const changeToml = `[frappe]
version = "16"
database = "mariadb"

[apps.frappe]
url = "../up/frappe"

[apps.erpnext]
url = "../up/erpnext"

[[sites]]
name = "site1.localhost"
default = true
apps = ["frappe", "erpnext"]
`

func fixture(t *testing.T, branch, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "frappe", "compat", "testdata", "frappe", branch, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// branchRepo makes a repository at dir with one orphan commit per branch,
// each holding the files given for it, and leaves the first branch out.
func branchRepo(t *testing.T, dir string, branches []string, files map[string]map[string]string) {
	t.Helper()
	for i, br := range branches {
		if i == 0 {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			git(t, dir, "init", "-q", "-b", br)
		} else {
			git(t, dir, "checkout", "-q", "--orphan", br)
			git(t, dir, "rm", "-rqf", ".")
		}
		for name, body := range files[br] {
			writeFile(t, filepath.Join(dir, name), body)
		}
		git(t, dir, "add", ".")
		git(t, dir, "commit", "-q", "-m", br)
	}
	git(t, dir, "checkout", "-q", branches[0])
}

var bothBranches = []string{"version-15", "version-16"}

// changeBench builds a v15 bench whose weg.toml asks for v16: frappe and
// erpnext cloned on version-15 from upstreams that also have version-16,
// with Frappe's real pyproject.toml and package.json on each branch, and
// one site. edit changes the upstream files before they are committed.
func changeBench(t *testing.T, toml string, edit func(frappe, erpnext map[string]map[string]string)) Bench {
	t.Helper()
	b, tmp := newBench(t, toml)
	frappe := map[string]map[string]string{}
	erpnext := map[string]map[string]string{}
	versions := map[string]string{"version-15": "15.129.0", "version-16": "16.62.2"}
	for _, br := range bothBranches {
		frappe[br] = map[string]string{
			"pyproject.toml":     fixture(t, br, "pyproject.toml"),
			"package.json":       fixture(t, br, "package.json"),
			"frappe/__init__.py": "__version__ = \"" + versions[br] + "\"\n",
		}
	}
	erpnext["version-15"] = map[string]string{
		"pyproject.toml": "[project]\nrequires-python = \">=3.11,<3.15\"\n\n" +
			"[tool.bench.frappe-dependencies]\nfrappe = \">=15.111.0,<16.0.0\"\n",
		"erpnext/__init__.py": "__version__ = \"15.128.0\"\n",
	}
	// ERPNext v16 has no engines in package.json.
	erpnext["version-16"] = map[string]string{
		"pyproject.toml": "[project]\nrequires-python = \">=3.14\"\n\n" +
			"[tool.bench.frappe-dependencies]\nfrappe = \">=16.60.0,<17.0.0\"\n",
		"package.json":        "{\"name\": \"erpnext\"}\n",
		"erpnext/__init__.py": "__version__ = \"16.62.0\"\n",
	}
	if edit != nil {
		edit(frappe, erpnext)
	}
	branchRepo(t, filepath.Join(tmp, "up", "frappe"), bothBranches, frappe)
	branchRepo(t, filepath.Join(tmp, "up", "erpnext"), bothBranches, erpnext)
	for _, app := range []string{"frappe", "erpnext"} {
		git(t, tmp, "clone", "-q", "-b", "version-15", filepath.Join(tmp, "up", app), b.appDir(app))
	}
	writeFile(t, b.siteConfigPath("site1.localhost"), "{\"db_name\": \"_a\"}\n")
	return b
}

func profiles(t *testing.T) (from, to compat.Profile) {
	t.Helper()
	from, err := compat.Lookup(15)
	if err != nil {
		t.Fatal(err)
	}
	to, err = compat.Lookup(16)
	if err != nil {
		t.Fatal(err)
	}
	return from, to
}

// plenty is a disk with room for any change.
func plenty(string) (uint64, error) { return 1 << 40, nil }

func preflightOf(b Bench, from, to compat.Profile, free func(string) (uint64, error)) (Report, error) {
	pf := &preflight{
		ctx: context.Background(), r: &isolatedGit{Runner: run.Exec{}}, b: b, from: from, to: to, free: free,
	}
	return pf.run()
}

// wantFailure checks that the preflight refused with preflight_failed and
// that one failure says each of want.
func wantFailure(t *testing.T, rep Report, err error, want ...string) {
	t.Helper()
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodePreflightFailed || errs.ExitCode(err) != errs.ExitRefused {
		t.Fatalf("err = %v, want a preflight_failed refusal", err)
	}
	for _, w := range want {
		if !slices.ContainsFunc(rep.Failures, func(f string) bool { return strings.Contains(f, w) }) {
			t.Errorf("no failure says %q in %q", w, rep.Failures)
		}
		if !strings.Contains(err.Error(), w) {
			t.Errorf("the refusal does not say %q: %v", w, err)
		}
	}
}

func TestPreflightPassesAReadyBenchAndSwitchesNothing(t *testing.T) {
	b := changeBench(t, changeToml, nil)
	before := map[string]string{}
	for _, app := range []string{"frappe", "erpnext"} {
		before[app] = git(t, b.appDir(app), "rev-parse", "HEAD")
	}
	from, to := profiles(t)
	rep, err := preflightOf(b, from, to, plenty)
	if err != nil || len(rep.Failures) > 0 || len(rep.Warnings) > 0 {
		t.Fatalf("Preflight = %+v, %v; want a clean pass", rep, err)
	}
	for _, app := range []string{"frappe", "erpnext"} {
		dir := b.appDir(app)
		if head := git(t, dir, "rev-parse", "HEAD"); head != before[app] {
			t.Errorf("apps/%s moved to %s", app, head)
		}
		if br := git(t, dir, "symbolic-ref", "--short", "HEAD"); br != "version-15" {
			t.Errorf("apps/%s is on %s, want version-15", app, br)
		}
		if status := git(t, dir, "status", "--porcelain"); status != "" {
			t.Errorf("apps/%s is dirty after the preflight: %q", app, status)
		}
	}
}

func TestPreflightRefusesAnAppWithChanges(t *testing.T) {
	b := changeBench(t, changeToml, nil)
	writeFile(t, filepath.Join(b.appDir("frappe"), "stray", "notes.txt"), "x\n")
	writeFile(t, filepath.Join(b.appDir("erpnext"), "erpnext", "__init__.py"), "__version__ = \"15.0.0\"\n")
	// An ignored file is not a change.
	writeFile(t, filepath.Join(b.appDir("erpnext"), ".git", "info", "exclude"), "*.pyc\n")
	writeFile(t, filepath.Join(b.appDir("erpnext"), "cached.pyc"), "x\n")
	from, to := profiles(t)
	rep, err := preflightOf(b, from, to, plenty)
	wantFailure(t, rep, err, "apps/frappe has uncommitted changes: ?? stray/notes.txt",
		"apps/erpnext has uncommitted changes: M erpnext/__init__.py")
	if strings.Contains(err.Error(), "cached.pyc") {
		t.Errorf("an ignored file was reported: %v", err)
	}
}

func TestPreflightRefusesAMissingTargetBranch(t *testing.T) {
	toml := strings.Replace(changeToml, "url = \"../up/erpnext\"", "url = \"../up/erpnext\"\nbranch = \"version-99\"", 1)
	b := changeBench(t, toml, nil)
	from, to := profiles(t)
	rep, err := preflightOf(b, from, to, plenty)
	wantFailure(t, rep, err, "apps/erpnext: branch version-99 could not be fetched from origin")
	if br := git(t, b.appDir("erpnext"), "symbolic-ref", "--short", "HEAD"); br != "version-15" {
		t.Errorf("apps/erpnext is on %s", br)
	}
}

func TestPreflightRefusesTooLittleDisk(t *testing.T) {
	b := changeBench(t, changeToml, nil)
	big := filepath.Join(b.Frappe.SitesDir(), "site1.localhost", "private", "files", "big")
	writeFile(t, big, strings.Repeat("x", 1<<20))
	need := uint64(versionChangeEnvBytes + versionChangeNodeBytes + versionChangeAssetsBytes + versionChangeMarginBytes)
	from, to := profiles(t)
	// Room for everything but the site's files.
	rep, err := preflightOf(b, from, to, func(dir string) (uint64, error) {
		if dir != b.Dir {
			t.Errorf("free space read for %s, want %s", dir, b.Dir)
		}
		return need, nil
	})
	wantFailure(t, rep, err, "the change needs about 4.1 GB free on the bench's disk")
	if got := treeBytes(filepath.Join(b.Frappe.SitesDir(), "site1.localhost")); got < 1<<20 {
		t.Errorf("site size %d, want at least the 1 MiB file", got)
	}
}

func TestPreflightChecksPythonAndNodeAtTheTarget(t *testing.T) {
	b := changeBench(t, changeToml, func(frappe, _ map[string]map[string]string) {
		frappe["version-16"]["pyproject.toml"] = "[project]\nrequires-python = \">=3.15\"\n"
		frappe["version-16"]["package.json"] = "{\"engines\": {\"node\": \"^26\"}}\n"
	})
	from, to := profiles(t)
	rep, err := preflightOf(b, from, to, plenty)
	wantFailure(t, rep, err,
		`apps/frappe at version-16 requires-python is ">=3.15", which does not admit Python 3.14`,
		`apps/frappe at version-16 engines.node is "^26", which does not admit Node 24`)
}

func TestPreflightPassesWhatTheBranchesDoNotDeclare(t *testing.T) {
	b := changeBench(t, changeToml, func(frappe, erpnext map[string]map[string]string) {
		frappe["version-16"]["package.json"] = "{\"name\": \"frappe\"}\n"
		delete(erpnext["version-16"], "package.json")
		erpnext["version-16"]["pyproject.toml"] = "[project]\nname = \"erpnext\"\n"
	})
	from, to := profiles(t)
	if rep, err := preflightOf(b, from, to, plenty); err != nil || len(rep.Warnings) > 0 {
		t.Fatalf("Preflight = %+v, %v; want a clean pass", rep, err)
	}
}

func TestPreflightChecksFrappeDependencies(t *testing.T) {
	// ERPNext pinned to version-15 needs Frappe below 16.
	toml := strings.Replace(changeToml, "url = \"../up/erpnext\"", "url = \"../up/erpnext\"\nbranch = \"version-15\"", 1)
	b := changeBench(t, toml, nil)
	from, to := profiles(t)
	rep, err := preflightOf(b, from, to, plenty)
	wantFailure(t, rep, err,
		`apps/erpnext at version-15 needs frappe ">=15.111.0,<16.0.0"; apps/frappe at version-16 is version 16.62.2`)
}

func TestPreflightWarnsOnAVersionItCannotRead(t *testing.T) {
	b := changeBench(t, changeToml, func(frappe, _ map[string]map[string]string) {
		frappe["version-16"]["frappe/__init__.py"] = "__version__ = \"16.x.x-develop\"\n"
	})
	from, to := profiles(t)
	rep, err := preflightOf(b, from, to, plenty)
	if err != nil {
		t.Fatalf("an unreadable version refused the change: %v", err)
	}
	want := `apps/erpnext at version-16 needs frappe ">=16.60.0,<17.0.0"; ` +
		`apps/frappe at version-16 is version "16.x.x-develop", which could not be compared`
	if !slices.Equal(rep.Warnings, []string{want}) {
		t.Errorf("warnings = %q, want %q", rep.Warnings, want)
	}
}

func TestPreflightRefusesAToolchainWegDoesNotSetUp(t *testing.T) {
	b := changeBench(t, changeToml, nil)
	from, to := profiles(t)
	to.PackageManager, to.PackageManagerVersion = "pnpm", "9"
	rep, err := preflightOf(b, from, to, plenty)
	wantFailure(t, rep, err, "Frappe v16 uses pnpm 9; weg sets up yarn 1 only",
		`weg.toml's Frappe version "16" does not resolve to the Frappe v16 toolchain`)
}

func TestPreflightRefusesAHeldMigrateLock(t *testing.T) {
	b := changeBench(t, changeToml, nil)
	path := filepath.Join(b.Frappe.SitesDir(), "site1.localhost", "locks", "bench_migrate.lock")
	from, to := profiles(t)

	// No lock file: nothing is created.
	if _, err := preflightOf(b, from, to, plenty); err != nil {
		t.Fatal(err)
	}
	if fsutil.FileExists(path) {
		t.Fatal("the preflight created the migrate lock file")
	}

	lock, err := fsutil.Lock(path)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := preflightOf(b, from, to, plenty)
	wantFailure(t, rep, err,
		"a migrate is still running on site1.localhost: sites/site1.localhost/locks/bench_migrate.lock is held")
	if err = lock.Unlock(); err != nil {
		t.Fatal(err)
	}

	// Released: the probe passes and leaves the file where it was.
	if _, err = preflightOf(b, from, to, plenty); err != nil {
		t.Fatal(err)
	}
	if !fsutil.FileExists(path) {
		t.Error("the preflight deleted the migrate lock file")
	}
}

func TestPreflightWarnsOnAMariaDBOutsideTheRange(t *testing.T) {
	b := changeBench(t, changeToml, nil)
	client := filepath.Join(b.Dir, ".devbox", "nix", "profile", "default", "bin", "mariadb")
	if err := os.MkdirAll(filepath.Dir(client), 0o755); err != nil {
		t.Fatal(err)
	}
	from, to := profiles(t)
	for version, warns := range map[string]bool{"11.8.2": false, "10.6.21": false, "12.0.2": true, "10.5.9": true} {
		script := "#!/bin/sh\necho 'mariadb from " + version + "-MariaDB, client 15.2 for linux (x86_64)'\n"
		if err := os.WriteFile(client, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		rep, err := preflightOf(b, from, to, plenty)
		if err != nil {
			t.Fatalf("%s: %v", version, err)
		}
		if got := len(rep.Warnings) > 0; got != warns {
			t.Errorf("MariaDB %s: warnings %q, want a warning %v", version, rep.Warnings, warns)
		}
	}
}

func TestPreflightWarnsOnAPathAppOutsideGit(t *testing.T) {
	toml := changeToml + "\n[apps.mine]\npath = \"../mine\"\n"
	b := changeBench(t, toml, nil)
	mine := filepath.Join(filepath.Dir(b.Dir), "mine")
	writeFile(t, filepath.Join(mine, "mine", "__init__.py"), "")
	symlink(t, mine, b.appDir("mine"))
	from, to := profiles(t)
	rep, err := preflightOf(b, from, to, plenty)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"apps/mine is not a git checkout; its code is not checked"}; !slices.Equal(rep.Warnings, want) {
		t.Errorf("warnings = %q, want %q", rep.Warnings, want)
	}
}

func TestPreflightReadsFreeSpace(t *testing.T) {
	free, err := freeBytes(t.TempDir())
	if err != nil || free == 0 {
		t.Errorf("freeBytes = %d, %v", free, err)
	}
}

func TestPreflightStoppedByAnInterruptIsNotARefusal(t *testing.T) {
	b := changeBench(t, changeToml, nil)
	from, to := profiles(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	pf := &preflight{ctx: ctx, r: &isolatedGit{Runner: run.Exec{}}, b: b, from: from, to: to, free: plenty}
	_, err := pf.run()
	if !errors.Is(err, context.Canceled) || errs.ExitCode(err) == errs.ExitRefused {
		t.Errorf("err = %v, want the context's error and no refusal", err)
	}
}

// A path app, such as the app layout's own app, is never switched: its
// checked-out tree, which the clean check holds to HEAD, must pass the
// Python, Node and frappe-dependencies checks as it is.
func TestPreflightChecksAPathAppOnItsOwnTree(t *testing.T) {
	toml := changeToml + "\n[apps.mine]\npath = \"../mine\"\n"
	b := changeBench(t, toml, nil)
	mine := filepath.Join(filepath.Dir(b.Dir), "mine")
	branchRepo(t, mine, []string{"main"}, map[string]map[string]string{"main": {
		"pyproject.toml": "[project]\nname = \"mine\"\nrequires-python = \">=3.15\"\n\n" +
			"[tool.bench.frappe-dependencies]\nfrappe = \">=17.0.0\"\n",
		"package.json":     "{\"engines\": {\"node\": \"^26\"}}\n",
		"mine/__init__.py": "__version__ = \"0.1.0\"\n",
	}})
	symlink(t, mine, b.appDir("mine"))
	from, to := profiles(t)
	g := &isolatedGit{Runner: run.Exec{}}
	pf := &preflight{ctx: context.Background(), r: g, b: b, from: from, to: to, free: plenty}
	rep, err := pf.run()
	wantFailure(t, rep, err,
		`apps/mine requires-python is ">=3.15", which does not admit Python 3.14`,
		`apps/mine engines.node is "^26", which does not admit Node 24`,
		`apps/mine needs frappe ">=17.0.0"; apps/frappe at version-16 is version 16.62.2`)
	for _, c := range g.calls {
		if slices.Contains(c, "fetch") && slices.Contains(c, b.appDir("mine")) {
			t.Errorf("the path app was fetched: %q", c)
		}
	}
	if br := git(t, mine, "symbolic-ref", "--short", "HEAD"); br != "main" {
		t.Errorf("mine is on %s, want main", br)
	}
}
