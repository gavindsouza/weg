package target

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/gavindsouza/weg/internal/creds"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/project"
	"github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/remote/site/sitetest"
	"github.com/gavindsouza/weg/internal/run"
)

// env returns a Getenv that holds an API key pair and points the
// credential store at an empty scratch directory.
func env(t *testing.T) func(string) string {
	t.Helper()
	vars := map[string]string{
		creds.EnvKeyVar:    "key",
		creds.EnvSecretVar: "secret",
		"XDG_CONFIG_HOME":  t.TempDir(),
	}
	return func(k string) string { return vars[k] }
}

// noEnv is a Getenv with no credential and an empty store.
func noEnv(t *testing.T) func(string) string {
	t.Helper()
	vars := map[string]string{"XDG_CONFIG_HOME": t.TempDir()}
	return func(k string) string { return vars[k] }
}

// tempDir returns a scratch directory with its symlinks resolved, as
// project.Find reports paths.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeFile(t *testing.T, path, content string, perm os.FileMode) {
	t.Helper()
	if err := fsutil.AtomicWriteString(path, content, perm); err != nil {
		t.Fatal(err)
	}
}

// bench lays out a bench with one site, site1, and an interpreter file
// that is never run.
func bench(t *testing.T) string {
	t.Helper()
	dir := tempDir(t)
	writeFile(t, filepath.Join(dir, "weg.toml"), "[frappe]\nversion = \"15\"\n\n[[sites]]\nname = \"site1\"\n", 0o644)
	writeFile(t, filepath.Join(dir, "sites", "site1", "site_config.json"), "{}\n", 0o644)
	writeFile(t, filepath.Join(dir, "env", "bin", "python"), "#!/bin/sh\nexit 99\n", 0o755)
	return dir
}

// export writes an export of siteURL with the site.toml writer and
// returns its root.
func export(t *testing.T, siteURL string) string {
	t.Helper()
	dir := tempDir(t)
	if err := site.NewSiteConfig(siteURL, "test").Save(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

// code returns the stable code of err.
func code(err error) string {
	var e *errs.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestURLWinsOverTheProject(t *testing.T) {
	s := sitetest.New(t)
	fake := &run.Fake{}
	got, where, err := Open(context.Background(), Options{
		Start: bench(t), URL: s.URL() + "/", Getenv: env(t), Runner: fake,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if want := (Where{Remote: true, URL: s.URL()}); where != want {
		t.Fatalf("where = %+v, want %+v", where, want)
	}
	if want := s.URL() + " (from --url)"; where.String() != want {
		t.Errorf("String() = %q, want %q", where.String(), want)
	}
	if _, err := got.Call(context.Background(), "frappe.ping", nil); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Errorf("a remote target ran %d processes", len(calls))
	}
}

func TestAnExportTargetsItsSite(t *testing.T) {
	s := sitetest.New(t)
	root := export(t, s.URL())
	sub := filepath.Join(root, "frappe", "doctype")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	got, where, err := Open(context.Background(), Options{Start: sub, Getenv: env(t)})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if want := (Where{Remote: true, URL: s.URL(), FromExport: true}); where != want {
		t.Fatalf("where = %+v, want %+v", where, want)
	}
	if want := s.URL() + " (the export's site)"; where.String() != want {
		t.Errorf("String() = %q, want %q", where.String(), want)
	}
	if _, ok := got.(remoteSite); !ok {
		t.Fatalf("an export target is %T, want the REST verbs", got)
	}
}

func TestABenchTargetsItsSiteThroughTheHelper(t *testing.T) {
	dir := bench(t)
	fake := &run.Fake{}
	var stdout, stderr bytes.Buffer
	got, where, err := Open(context.Background(), Options{
		Start: filepath.Join(dir, "sites"), User: "ops@example.com", Getenv: noEnv(t),
		Runner: fake, CacheDir: "/cache", Stdout: &stdout, Stderr: &stderr,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if want := (Where{Bench: dir, Site: "site1"}); where != want {
		t.Fatalf("where = %+v, want %+v", where, want)
	}
	if want := "site1 (bench " + dir + ")"; where.String() != want {
		t.Errorf("String() = %q, want %q", where.String(), want)
	}
	c, ok := got.(*frappe.Client)
	if !ok {
		t.Fatalf("a bench target is %T, want *frappe.Client", got)
	}
	if c.Bench.Dir != dir || c.Site != "site1" || c.User != "ops@example.com" || c.CacheDir != "/cache" {
		t.Errorf("client = %+v", c)
	}
	if c.Stdout != &stderr || c.Stderr != &stderr {
		t.Error("the helper's output must go to stderr, never to the command's stdout")
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Errorf("resolving a local target ran %d processes", len(calls))
	}
}

func TestSiteFlagPicksTheLocalSite(t *testing.T) {
	dir := bench(t)
	writeFile(t, filepath.Join(dir, "sites", "site2", "site_config.json"), "{}\n", 0o644)
	_, where, err := Open(context.Background(), Options{Start: dir, Site: "site2", Getenv: noEnv(t)})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if where.Site != "site2" || where.Remote {
		t.Errorf("where = %+v, want local site2", where)
	}
}

func TestSiteAndUserAreRefusedOnARemoteTarget(t *testing.T) {
	s := sitetest.New(t)
	for name, o := range map[string]Options{
		"--site with --url":    {URL: s.URL(), Site: "site1"},
		"--user with --url":    {URL: s.URL(), User: "ops@example.com"},
		"--site in an export":  {Start: export(t, s.URL()), Site: "site1"},
		"--user in an export":  {Start: export(t, s.URL()), User: "ops@example.com"},
		"no credential needed": {URL: s.URL(), Site: "site1", Getenv: noEnv(t)},
	} {
		t.Run(name, func(t *testing.T) {
			if o.Getenv == nil {
				o.Getenv = env(t)
			}
			_, _, err := Open(context.Background(), o)
			if errs.ExitCode(err) != errs.ExitUsage || code(err) != errs.CodeUsage {
				t.Fatalf("err = %v (exit %d), want a usage error", err, errs.ExitCode(err))
			}
		})
	}
	if n := len(s.Requests()); n != 0 {
		t.Errorf("a refused target made %d requests", n)
	}
}

func TestSiteURLScheme(t *testing.T) {
	for raw, want := range map[string]string{
		"https://x.example.com/":     "https://x.example.com",
		"http://x.example.com:8000":  "http://x.example.com:8000",
		"x.example.com":              "https://x.example.com",
		"localhost:8000":             "http://localhost:8000",
		"127.0.0.1:8000":             "http://127.0.0.1:8000",
		"site.local":                 "http://site.local",
		"ftp://x.example.com":        "",
		"file:///etc/passwd":         "",
		"https://":                   "",
		"javascript:alert(1)":        "",
		"ssh://git@x.example.com/a":  "",
		"x.example.com/some/path/":   "https://x.example.com/some/path",
		"HTTPS://X.EXAMPLE.COM/path": "https://X.EXAMPLE.COM/path",
	} {
		got, err := siteURL(raw)
		if want == "" {
			if errs.ExitCode(err) != errs.ExitUsage {
				t.Errorf("siteURL(%q) = %q, %v; want a usage error", raw, got, err)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("siteURL(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
}

func TestMissingCredentialPassesThrough(t *testing.T) {
	s := sitetest.New(t)
	_, _, err := Open(context.Background(), Options{URL: s.URL(), Getenv: noEnv(t)})
	if code(err) != errs.CodeNoCredentials {
		t.Fatalf("err = %v, want %s", err, errs.CodeNoCredentials)
	}
}

func TestFlagsGiveTheCredential(t *testing.T) {
	s := sitetest.New(t)
	got, _, err := Open(context.Background(), Options{
		URL: s.URL(), APIKey: "k", APISecret: "s", Getenv: noEnv(t),
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	r, ok := got.(remoteSite)
	if !ok || r.c.APIKey != "k" || r.c.APISecret != "s" {
		t.Fatalf("site = %#v, want the flags' key and secret", got)
	}
}

func TestEnvironmentGivesTheCredential(t *testing.T) {
	s := sitetest.New(t)
	got, _, err := Open(context.Background(), Options{URL: s.URL(), Getenv: env(t)})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	r, ok := got.(remoteSite)
	if !ok || r.c.APIKey != "key" || r.c.APISecret != "secret" {
		t.Fatalf("site = %#v, want the environment's key and secret", got)
	}
}

func TestAnAppLayoutTargetsTheBenchInWeg(t *testing.T) {
	root := tempDir(t)
	writeFile(t, filepath.Join(root, "pyproject.toml"),
		"[project]\nname = \"my-app\"\n\n[tool.weg.frappe]\nversion = \"16\"\n\n"+
			"[[tool.weg.sites]]\nname = \"site1\"\n", 0o644)
	bench := filepath.Join(root, ".weg", "bench")
	writeFile(t, filepath.Join(bench, "sites", "site1", "site_config.json"), "{}\n", 0o644)
	writeFile(t, filepath.Join(bench, "env", "bin", "python"), "#!/bin/sh\nexit 99\n", 0o755)
	_, where, err := Open(context.Background(), Options{Start: root, Getenv: noEnv(t), Runner: &run.Fake{}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if want := (Where{Bench: bench, Site: "site1"}); where != want {
		t.Errorf("where = %+v, want %+v", where, want)
	}
}

// An older weg's bench directly in .weg/ is refused with the command that
// re-initialises it, before anything runs.
func TestAnOldLayoutIsRefusedWithItsRemedy(t *testing.T) {
	root := tempDir(t)
	writeFile(t, filepath.Join(root, "pyproject.toml"), "[project]\nname = \"my-app\"\n\n[tool.weg]\n", 0o644)
	writeFile(t, filepath.Join(root, ".weg", "sites", "site1", "site_config.json"), "{}\n", 0o644)
	writeFile(t, filepath.Join(root, ".weg", "env", "bin", "python"), "#!/bin/sh\nexit 99\n", 0o755)
	fake := &run.Fake{}
	_, _, err := Open(context.Background(), Options{Start: root, Getenv: noEnv(t), Runner: fake})
	if code(err) != errs.CodeOldLayout || errs.ExitCode(err) != errs.ExitUsage {
		t.Fatalf("err = %v, want an old_layout usage error", err)
	}
	if want := project.OldLayoutMessage(root); err.Error() != want {
		t.Errorf("message = %q, want %q", err.Error(), want)
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Errorf("an old layout ran %d processes", len(calls))
	}
}
