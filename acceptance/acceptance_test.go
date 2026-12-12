// Package acceptance runs the weg binary end to end. Each script under
// testdata/script states the intended contract of one command: data on
// stdout, chatter on stderr, --json where promised and the documented exit
// codes. A script legacy code does not meet yet is listed in
// testdata/xfail.txt with the phase that fixes it, and must keep failing
// until then.
//
// Every tool weg starts is a shim from shims_test.go, and the only site is
// the fake one in fakesite_test.go. Setup refuses to run a script whose
// PATH could reach a real tool or service.
package acceptance

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/gavindsouza/weg/internal/cli"
	"github.com/gavindsouza/weg/internal/creds"
	"github.com/gavindsouza/weg/internal/run"
)

const (
	scriptDir = "testdata/script"
	xfailFile = "testdata/xfail.txt"
)

// shimmed are the tools that must resolve to a shim, and unreachable the
// ones that must not resolve at all: the machine's real databases.
var (
	shimmed     = []string{"devbox", "uv", "yarn", "process-compose", "bench", "git", "gh", "nix"}
	unreachable = []string{"mysql", "mariadb", "redis-cli"}
)

// host holds what TestMain resolved from the real PATH before testscript
// put its shim directory first.
var host struct {
	git  string
	dirs []string
	err  error
}

func TestMain(m *testing.M) {
	resolveHost()
	testscript.Main(m, map[string]func(){
		"weg":             runWeg,
		"devbox":          shim("devbox"),
		"nix":             shim("nix"),
		"uv":              shim("uv"),
		"yarn":            shim("yarn"),
		"process-compose": shimProcessCompose,
		"bench":           shim("bench"),
		"git":             shimGit,
		"gh":              shimGh,
	})
}

// runWeg runs weg in process with the keyring trap in place of the system
// keyring, so no script can reach the machine's keyring.
func runWeg() {
	creds.UseKeyring(trapKeyring{})
	os.Exit(cli.Main())
}

// trapKeyring is the keyring every script's weg sees. Each call appends a
// line to $CALLS/keyring, so a script can prove a run never reached the
// keyring, and fails, as a keyring that cannot be unlocked would.
type trapKeyring struct{}

func (trapKeyring) Get(service, user string) (string, error) {
	return "", trapCall("get", service, user)
}

func (trapKeyring) Set(service, user, _ string) error {
	return trapCall("set", service, user)
}

func (trapKeyring) Delete(service, user string) error {
	return trapCall("delete", service, user)
}

var errTrapKeyring = errors.New("the acceptance keyring refuses every call")

// trapCall records one keyring call in $CALLS/keyring. It never records a
// secret.
func trapCall(op, service, user string) error {
	root, err := os.OpenRoot(os.Getenv("CALLS"))
	if err != nil {
		return errors.Join(errTrapKeyring, err)
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile("keyring", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return errors.Join(errTrapKeyring, err)
	}
	_, werr := fmt.Fprintf(f, "%s %s %s\n", op, service, user)
	return errors.Join(errTrapKeyring, werr, f.Close())
}

// resolveHost finds the real git and the directories of the few host
// tools scripts may use. In a shim process the result is unused.
func resolveHost() {
	git, err := run.LookPath("git")
	if err != nil {
		host.err = err
		return
	}
	host.git = git
	host.dirs = []string{filepath.Dir(git)}
	for _, name := range []string{"sh", "cat", "env"} {
		p, err := run.LookPath(name)
		if err != nil {
			host.err = err
			return
		}
		if dir := filepath.Dir(p); !slices.Contains(host.dirs, dir) {
			host.dirs = append(host.dirs, dir)
		}
	}
}

// setup isolates one script from the machine: its own HOME and git config,
// a PATH of shims and a few host tools, a proxy that refuses every
// connection, and a fresh fake site.
func setup(env *testscript.Env) error {
	if host.err != nil {
		return fmt.Errorf("resolve host tools: %w", host.err)
	}
	home := filepath.Join(env.WorkDir, "home")
	calls := filepath.Join(env.WorkDir, "calls")
	for _, dir := range []string{home, calls, filepath.Join(env.WorkDir, "golden")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	gitconfig := filepath.Join(home, ".gitconfig")
	if err := os.WriteFile(gitconfig, []byte(gitConfig), 0o644); err != nil {
		return err
	}
	for _, kv := range [][2]string{
		{"HOME", home},
		{"XDG_CONFIG_HOME", filepath.Join(home, ".config")},
		{"XDG_CACHE_HOME", filepath.Join(home, ".cache")},
		{"XDG_DATA_HOME", filepath.Join(home, ".local", "share")},
		{"XDG_STATE_HOME", filepath.Join(home, ".local", "state")},
		{"GIT_CONFIG_NOSYSTEM", "1"},
		{"GIT_CONFIG_GLOBAL", gitconfig},
		{"HTTPS_PROXY", "http://127.0.0.1:9"},
		{"HTTP_PROXY", "http://127.0.0.1:9"},
		{"NO_PROXY", "127.0.0.1,localhost"},
		{"WEG_HTTP_TIMEOUT", "5"},
		{"TZ", "UTC"},
		{"GORACE", raceOptions()},
		{"WEG_TEST_REAL_GIT", host.git},
		{"CALLS", calls},
	} {
		env.Setenv(kv[0], kv[1])
	}
	shimDir, _, _ := strings.Cut(env.Getenv("PATH"), string(os.PathListSeparator))
	path := append([]string{shimDir}, host.dirs...)
	env.Setenv("PATH", strings.Join(path, string(os.PathListSeparator)))
	if err := checkPath(shimDir, path); err != nil {
		return err
	}
	if err := copyGoldens(filepath.Join(env.WorkDir, "golden")); err != nil {
		return err
	}
	site := newFakeSite(env.T())
	env.Values[siteKey{}] = site
	env.Setenv("SITE", site.server.URL)
	// SITE_PORT is the fake site's port, for a bench whose web port
	// must reach it.
	env.Setenv("SITE_PORT", site.server.URL[strings.LastIndex(site.server.URL, ":")+1:])
	// SITE2 is the same site under a second host name, for scripts that
	// need two hosts.
	env.Setenv("SITE2", strings.Replace(site.server.URL, "127.0.0.1", "localhost", 1))
	env.Defer(site.server.Close)
	return nil
}

// raceOptions shortens the second a race-enabled binary sleeps before it
// exits, which -race would otherwise add to every weg and shim run, and
// keeps any other options the caller set.
func raceOptions() string {
	opts := os.Getenv("GORACE")
	if strings.Contains(opts, "atexit_sleep_ms") {
		return opts
	}
	return strings.TrimSpace(opts + " atexit_sleep_ms=10")
}

const gitConfig = `[user]
	name = Weg Test
	email = weg-test@example.com
[commit]
	gpgsign = false
[tag]
	gpgsign = false
[init]
	defaultBranch = main
[core]
	hooksPath = /dev/null
`

// checkPath is the safety net for the machine the suite runs on: every
// shimmed tool must resolve to the shim directory, and no real database
// client may resolve at all.
func checkPath(shimDir string, path []string) error {
	for _, name := range shimmed {
		dir, ok := findIn(name, path)
		if !ok {
			return fmt.Errorf("unsafe PATH: %s has no shim in %s", name, shimDir)
		}
		if dir != shimDir {
			return fmt.Errorf("unsafe PATH: %s resolves in %s, not to the shim in %s", name, dir, shimDir)
		}
	}
	for _, name := range unreachable {
		if dir, ok := findIn(name, path); ok {
			return fmt.Errorf("unsafe PATH: %s resolves in %s", name, dir)
		}
	}
	return nil
}

// findInPath returns the first directory of a PATH string holding an
// executable file name.
func findInPath(name, path string) (string, bool) {
	return findIn(name, filepath.SplitList(path))
}

func findIn(name string, dirs []string) (string, bool) {
	for _, dir := range dirs {
		info, err := os.Stat(filepath.Join(dir, name))
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return dir, true
		}
	}
	return "", false
}

// copyGoldens copies the legacy help goldens into $WORK/golden, so help
// scripts compare against the same files the legacy golden test reads.
func copyGoldens(dst string) error {
	files, err := filepath.Glob("../tests/testdata/*.golden")
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no golden files under ../tests/testdata")
	}
	root, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		if err := root.WriteFile(filepath.Base(f), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// workRoot returns the directory the scripts' $WORK directories go in:
// a fresh one under /tmp, removed when the test ends. The default, under
// TMPDIR, can be deep enough to push a bench's .weg/run/pc.sock past the
// 107 bytes a unix socket path may have, which would move the socket out
// of the bench.
func workRoot(t *testing.T) string {
	t.Helper()
	dir := fmt.Sprintf("/tmp/wacc-%d-%d", os.Getpid(), time.Now().UnixNano())
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("remove the script directories: %v", err)
		}
	})
	return dir
}

func params(root string, files []string) testscript.Params {
	return testscript.Params{
		WorkdirRoot:         root,
		Files:               files,
		Setup:               setup,
		Cmds:                commands(),
		RequireExplicitExec: true,
		RequireUniqueNames:  true,
	}
}

// xfail is one entry of testdata/xfail.txt.
type xfail struct {
	script string
	phase  string
	reason string
}

// readXfail parses testdata/xfail.txt: "<script> <phase> <reason...>" per
// line, blank lines and # comments allowed.
func readXfail(t *testing.T) map[string]xfail {
	t.Helper()
	f, err := os.Open(xfailFile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	entries := map[string]xfail{}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			t.Fatalf("%s:%d: want <script> <phase> <reason>, got %q", xfailFile, n, line)
		}
		if _, dup := entries[fields[0]]; dup {
			t.Fatalf("%s:%d: %s is listed twice", xfailFile, n, fields[0])
		}
		entries[fields[0]] = xfail{fields[0], fields[1], strings.Join(fields[2:], " ")}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return entries
}

// scripts returns the script names under testdata/script, without the
// .txtar suffix.
func scripts(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(scriptDir, "*.txtar"))
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, strings.TrimSuffix(filepath.Base(f), ".txtar"))
	}
	return names
}

func scriptFile(name string) string {
	return filepath.Join(scriptDir, name+".txtar")
}

func TestScripts(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("the acceptance suite does not run under -short")
	}
	all := scripts(t)
	expected := readXfail(t)
	for name := range expected {
		if !slices.Contains(all, name) {
			t.Errorf("%s names %s, which has no script", xfailFile, name)
		}
	}
	root := workRoot(t)
	var passing []string
	for _, name := range all {
		if _, ok := expected[name]; !ok {
			passing = append(passing, scriptFile(name))
		}
	}
	if len(passing) > 0 {
		testscript.Run(t, params(root, passing))
	}
	t.Run("xfail", func(t *testing.T) {
		t.Parallel()
		for _, x := range expected {
			if !slices.Contains(all, x.script) {
				continue
			}
			t.Run(x.script, func(t *testing.T) {
				t.Parallel()
				runExpectedFailure(t, root, x)
			})
		}
	})
}

// scriptLineFailure matches the line testscript logs when a script command
// fails; setup failures are logged at line 0 and do not match.
var scriptLineFailure = regexp.MustCompile(`(?m)^FAIL: \S+:([1-9]\d*): .*$`)

// runExpectedFailure runs one listed script and passes only when it fails
// at a script line. A pass means the listed phase landed early or the
// script stopped testing anything; either way the entry must go.
func runExpectedFailure(t *testing.T, root string, x xfail) {
	t.Helper()
	rec := &recorder{}
	rec.do(func() { testscript.RunT(rec, params(root, []string{scriptFile(x.script)})) })
	log := rec.String()
	switch {
	case rec.skipped:
		t.Skip(log)
	case !rec.failed:
		t.Log(log)
		t.Fatalf("unexpected pass: remove it from %s", xfailFile)
	}
	line := scriptLineFailure.FindString(log)
	if line == "" {
		t.Log(log)
		t.Fatalf("%s failed before running a script line; only script failures are expected", x.script)
	}
	t.Logf("expected failure (phase %s: %s)\n%s", x.phase, x.reason, line)
}

// recorder is a testscript.T that records the outcome of a script instead
// of reporting it, so an expected failure can be checked rather than
// failing the suite.
type recorder struct {
	mu      sync.Mutex
	log     strings.Builder
	failed  bool
	skipped bool
}

var _ testscript.T = (*recorder)(nil)

// do runs f on its own goroutine, where FailNow and Skip may end it.
func (r *recorder) do(f func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	<-done
}

func (r *recorder) Log(args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, _ = fmt.Fprintln(&r.log, args...)
}

func (r *recorder) Skip(args ...any) {
	r.Log(args...)
	r.mu.Lock()
	r.skipped = true
	r.mu.Unlock()
	runtime.Goexit()
}

func (r *recorder) Fatal(args ...any) {
	r.Log(args...)
	r.FailNow()
}

func (r *recorder) FailNow() {
	r.mu.Lock()
	r.failed = true
	r.mu.Unlock()
	runtime.Goexit()
}

// Parallel is a no-op: each recorder runs one script.
func (r *recorder) Parallel() {}

func (r *recorder) Run(_ string, f func(testscript.T)) {
	r.do(func() { f(r) })
}

func (r *recorder) Verbose() bool { return testing.Verbose() }

func (r *recorder) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.log.String()
}

// ownerCommands are the commands the owner uses; each needs a script whose
// name starts with its slug.
var ownerCommands = []string{
	// Local environment.
	"new", "init", "sync", "start", "stop", "test",
	// Remote sites.
	"remote_clone", "remote_pull", "remote_push",
	// Shell access.
	"doc", "call", "db_query", "py", "exec", "bench",
}

func TestOwnerCommandsCovered(t *testing.T) {
	t.Parallel()
	all := scripts(t)
	for _, slug := range ownerCommands {
		if !slices.ContainsFunc(all, func(name string) bool { return strings.HasPrefix(name, slug) }) {
			t.Errorf("no script under %s starts with %s", scriptDir, slug)
		}
	}
}
