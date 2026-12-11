package env

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/services"
)

const (
	fakeCommit  = "c0ffee00c0ffee00c0ffee00c0ffee00c0ffee00"
	fakeVersion = "Process Compose\nVersion:        v1.124.0\n"
	fakeDBList  = `[{"name":"mariadb","status":"Running","pid":1073741900},` +
		`{"name":"redis","status":"Running","pid":1073741901}]`
)

// runtimeDirs numbers the short socket directories of this test process.
var runtimeDirs atomic.Int64

// applyOpts sends progress to buf, installs the helper in a temp dir and
// puts the socket fallback in a short directory of its own: a temp bench
// is too deep for a socket inside it.
func applyOpts(t *testing.T, buf *bytes.Buffer) ApplyOptions {
	t.Helper()
	runtime := fmt.Sprintf("/tmp/wenv-%d-%d", os.Getpid(), runtimeDirs.Add(1))
	if err := os.Mkdir(runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(runtime) })
	return ApplyOptions{
		Progress: buf,
		CacheDir: t.TempDir(),
		Getenv: func(k string) string {
			if k == "XDG_RUNTIME_DIR" {
				return runtime
			}
			return ""
		},
	}
}

// line renders a call as what it runs. A launch through the helper shows
// the argv the helper starts: "[devbox] " in front when devbox wraps it,
// then "exec <cwd>: <argv>" or "bench <args>". Paths read relative to the
// bench as $B.
func line(c run.Cmd, bench string) string {
	prefix := ""
	if c.Name == "devbox" && slices.Contains(c.Args, "--") {
		prefix = "[devbox] "
	}
	for _, kv := range c.Env {
		if v, ok := strings.CutPrefix(kv, "WEG_EXEC_ARGV="); ok {
			var launch struct {
				Cwd  string   `json:"cwd"`
				Argv []string `json:"argv"`
			}
			if err := json.Unmarshal([]byte(v), &launch); err != nil {
				return "bad WEG_EXEC_ARGV " + v
			}
			return strings.ReplaceAll(prefix+"exec "+launch.Cwd+": "+strings.Join(launch.Argv, " "), bench, "$B")
		}
		if v, ok := strings.CutPrefix(kv, "WEG_FRAPPE_ARGV="); ok {
			var args []string
			if err := json.Unmarshal([]byte(v), &args); err != nil {
				return "bad WEG_FRAPPE_ARGV " + v
			}
			return strings.ReplaceAll(prefix+"bench "+strings.Join(args[1:], " "), bench, "$B")
		}
	}
	text := strings.Join(append([]string{c.Name}, c.Args...), " ")
	if c.Dir != "" {
		text = c.Dir + ": " + text
	}
	return strings.ReplaceAll(text, bench, "$B")
}

// lines renders every call, leaving out the repeated process list polls.
func lines(f *run.Fake, bench string) []string {
	var out []string
	for _, c := range f.Calls() {
		l := line(c, bench)
		if strings.Contains(l, "process list") && slices.Contains(out, l) {
			continue
		}
		out = append(out, l)
	}
	return out
}

func loadState(t *testing.T, dir string) *state.State {
	t.Helper()
	st, err := state.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestApplyRunsEveryStepInOrderAndRecordsWhatItCreated(t *testing.T) {
	b, tmp := newBench(t, benchToml)
	if err := os.MkdirAll(filepath.Join(tmp, "mine"), 0o755); err != nil {
		t.Fatal(err)
	}
	plan, err := Compute(context.Background(), &run.Fake{}, b, &state.State{Version: state.Version})
	if err != nil {
		t.Fatal(err)
	}
	f := &run.Fake{}
	f.Register(`process-compose version -U -u \S+$`, fakeVersion, 0)
	f.Register(`process-compose up -t=false -U -u \S+ -f \S+ --ordered-shutdown mariadb redis$`, "", 0)
	f.Register(`process-compose process list -o json -U -u \S+$`, fakeDBList, 0)
	f.Register(`^devbox install$`, "", 0)
	f.Register(`^devbox run -c `, "", 0)
	f.Register(`^git clone `, "", 0)
	f.Register(`^git --no-optional-locks -C \S+ rev-parse HEAD$`, fakeCommit+"\n", 0)
	f.Register(`/mariadb-admin --no-defaults -S \S+ (ping|-u root status)$`, "", 0)
	var progress bytes.Buffer
	if err = Apply(context.Background(), f, b, plan, applyOpts(t, &progress)); err != nil {
		t.Fatalf("Apply: %v\n%s", err, progress.String())
	}
	f.Verify(t)

	got := lines(f, b.Dir)
	sock := "$B/.devbox/virtenv/mariadb/run/mysql.sock"
	admin := `$B: $B/.devbox/nix/profile/default/bin/mariadb-admin --no-defaults -S ` + sock
	wantSeq := []string{
		"$B: devbox install",
		"$B: git clone --depth 1 --branch version-15 --single-branch https://github.com/frappe/frappe apps/frappe",
		"$B: git clone --depth 1 --branch version-15 --single-branch https://github.com/frappe/erpnext apps/erpnext",
		// The helper needs env/bin/python, so uv runs behind devbox itself.
		"$B: devbox run -c $B -- uv venv $B/env --python 3.11 --seed --link-mode=copy --clear",
		"git --no-optional-locks -C $B/apps/frappe rev-parse HEAD",
		"git --no-optional-locks -C $B/apps/erpnext rev-parse HEAD",
		"[devbox] bench frappe build",
		admin + " ping",
		admin + " -u root status",
		"[devbox] bench frappe new-site one.localhost --admin-password=admin --db-root-username=root " +
			"--db-root-password=admin --db-socket=" + sock,
		"[devbox] bench frappe --site one.localhost install-app erpnext mine",
		"[devbox] bench frappe new-site two.localhost --admin-password=admin --db-root-username=root " +
			"--db-root-password=admin --db-socket=" + sock,
	}
	if missing := notInOrder(got, wantSeq); missing != "" {
		t.Errorf("%q not run in order; calls:\n%s", missing, strings.Join(got, "\n"))
	}
	// Python and Node install nothing here: the fake clones hold no
	// pyproject.toml or package.json.
	for _, l := range got {
		if strings.Contains(l, "uv pip") || strings.Contains(l, "yarn") || strings.Contains(l, "switch") {
			t.Errorf("unexpected call %q", l)
		}
	}

	st := loadState(t, b.Dir)
	link := "link:" + filepath.Join(tmp, "mine")
	commits := map[string]string{"frappe": fakeCommit, "erpnext": fakeCommit, "mine": link}
	want := &state.State{
		Version:  state.Version,
		Frappe:   "15",
		Sites:    []string{"one.localhost", "two.localhost"},
		Apps:     []string{"frappe", "erpnext", "mine"},
		SiteApps: map[string][]string{"one.localhost": {"erpnext", "mine"}},
		Env: &state.Env{
			Python: "3.11", Installed: commits, NodeInstalled: commits, Built: commits,
		},
	}
	if g, w := mustJSON(t, st), mustJSON(t, want); g != w {
		t.Errorf("state =\n%s\nwant\n%s", g, w)
	}
	if target, err := os.Readlink(b.appDir("mine")); err != nil || target != filepath.Join(tmp, "mine") {
		t.Errorf("apps/mine links to %q, %v", target, err)
	}
	for _, w := range []string{"==> layout\n", "==> new-site two.localhost\n", "MariaDB and Redis keep running"} {
		if !strings.Contains(progress.String(), w) {
			t.Errorf("progress lacks %q:\n%s", w, progress.String())
		}
	}
}

// notInOrder returns the first of want that does not follow the one
// before it in got, or "".
func notInOrder(got, want []string) string {
	i := 0
	for _, w := range want {
		j := slices.Index(got[i:], w)
		if j < 0 {
			return w
		}
		i += j + 1
	}
	return ""
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestApplyRunsToolsInTheBenchEnvironment(t *testing.T) {
	plan := Plan{Steps: []Step{
		{ID: "python-env", Kind: KindPythonEnv},
		{ID: "python-install:erpnext", Kind: KindPythonInstall, Target: "erpnext"},
		{ID: "node-install:frappe", Kind: KindNodeInstall, Target: "frappe"},
		{ID: "build", Kind: KindBuild},
	}}
	for _, tt := range []struct {
		name   string
		devbox bool
		want   []string
	}{
		{"directly", false, []string{
			"$B: uv venv $B/env --python 3.11 --seed --link-mode=copy --clear",
			"$B: uv pip install --python env/bin/python -e apps/erpnext --override uv-overrides.txt",
			"$B/apps/frappe: yarn install",
			"bench frappe build",
		}},
		{"through devbox", true, []string{
			// Not through the helper: env/bin/python does not exist yet.
			"$B: devbox run -c $B -- uv venv $B/env --python 3.11 --seed --link-mode=copy --clear",
			"[devbox] exec $B: uv pip install --python env/bin/python -e apps/erpnext --override uv-overrides.txt",
			"[devbox] exec $B/apps/frappe: yarn install",
			"[devbox] bench frappe build",
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b, _ := newBench(t, benchToml)
			writeFile(t, filepath.Join(b.appDir("erpnext"), "pyproject.toml"), "")
			writeFile(t, filepath.Join(b.appDir("frappe"), "package.json"), "{}")
			writeFile(t, filepath.Join(b.Dir, "uv-overrides.txt"), "redis==4.5.5\n")
			if tt.devbox {
				writeFile(t, b.devboxPath(), "{}\n")
			}
			f := &run.Fake{}
			f.Register(`^git `, fakeCommit+"\n", 0)
			f.Register(`.`, "", 0)
			var progress bytes.Buffer
			if err := Apply(context.Background(), f, b, plan, applyOpts(t, &progress)); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, l := range lines(f, b.Dir) {
				if !strings.HasPrefix(l, "git ") {
					got = append(got, l)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("calls =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
			for _, c := range f.Calls() {
				if c.Name == "git" {
					continue
				}
				if c.Stdout != &progress || c.Stderr != &progress {
					t.Errorf("%s does not write to progress", line(c, b.Dir))
				}
			}
		})
	}
}

// A weg bench is a dev bench: the install adds what an app lists for
// `bench setup requirements --dev`, and a malformed list stops the step.
func TestApplyInstallsAnAppsBenchDevDependencies(t *testing.T) {
	plan := Plan{Steps: []Step{{ID: "python-install:frappe", Kind: KindPythonInstall, Target: "frappe"}}}
	b, _ := newBench(t, benchToml)
	writeFile(t, filepath.Join(b.appDir("frappe"), "pyproject.toml"), "[project]\nname = \"frappe\"\n\n"+
		"[tool.bench.dev-dependencies]\ncoverage = \"~=6.5.0\"\nFaker = \"~=18.10.1\"\nresponses = \"==0.23.1\"\n")
	f := &run.Fake{}
	f.Register(`^git `, fakeCommit+"\n", 0)
	f.Register(`.`, "", 0)
	if err := Apply(context.Background(), f, b, plan, applyOpts(t, &bytes.Buffer{})); err != nil {
		t.Fatal(err)
	}
	want := "$B: uv pip install --python env/bin/python -e apps/frappe Faker~=18.10.1 coverage~=6.5.0 responses==0.23.1"
	var got []string
	for _, l := range lines(f, b.Dir) {
		if !strings.HasPrefix(l, "git ") {
			got = append(got, l)
		}
	}
	if !slices.Equal(got, []string{want}) {
		t.Errorf("calls =\n%s\nwant\n%s", strings.Join(got, "\n"), want)
	}

	writeFile(t, filepath.Join(b.appDir("frappe"), "pyproject.toml"), "[tool.bench.dev-dependencies]\ncoverage = 6\n")
	f = &run.Fake{}
	f.Register(`^git `, fakeCommit+"\n", 0)
	err := Apply(context.Background(), f, b, plan, applyOpts(t, &bytes.Buffer{}))
	if code := errs.ToPayload(err).Code; err == nil || code != errs.CodeConfig {
		t.Errorf("Apply = %v (code %q), want a config error", err, code)
	}
}

func TestApplyRecordsNothingForAFailingStep(t *testing.T) {
	b, _ := newBench(t, benchToml)
	writeFile(t, filepath.Join(b.appDir("erpnext"), "pyproject.toml"), "")
	plan := Plan{Steps: []Step{
		{ID: "fetch-app:erpnext", Kind: KindFetchApp, Target: "erpnext", Ref: "version-15"},
		{ID: "python-install:erpnext", Kind: KindPythonInstall, Target: "erpnext"},
		{ID: "build", Kind: KindBuild},
	}}
	f := &run.Fake{}
	f.Register(`^git clone `, "", 0)
	f.Register(`^uv pip install `, "", 1)
	var progress bytes.Buffer
	err := Apply(context.Background(), f, b, plan, applyOpts(t, &progress))
	if err == nil {
		t.Fatal("Apply succeeded with a failing install")
	}
	f.Verify(t)
	st := loadState(t, b.Dir)
	if !slices.Equal(st.Apps, []string{"erpnext"}) || st.Env != nil || st.Frappe != "" {
		t.Errorf("state = %s, want only the fetched app", mustJSON(t, st))
	}
	if strings.Contains(progress.String(), "==> build") {
		t.Error("build ran after a failed step")
	}
}

func TestApplyRefusesADirtySwitch(t *testing.T) {
	b, _ := newBench(t, benchToml)
	plan := Plan{Steps: []Step{{ID: "switch-app:erpnext", Kind: KindSwitchApp, Target: "erpnext", Ref: "version-16"}}}
	f := &run.Fake{}
	f.Register(`^git --no-optional-locks -C \S+/apps/erpnext status --porcelain$`, " M erpnext/hooks.py\n", 0)
	err := Apply(context.Background(), f, b, plan, applyOpts(t, &bytes.Buffer{}))
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeUncommittedChanges || errs.ExitCode(err) != errs.ExitRefused {
		t.Fatalf("Apply = %v, want an uncommitted_changes refusal", err)
	}
	if calls := f.Calls(); len(calls) != 1 {
		t.Errorf("ran %d commands, want only the status check", len(calls))
	}
	if exists(filepath.Join(b.Dir, ".weg", "state.json")) {
		t.Error("a refused switch wrote the state")
	}
}

func TestApplySwitchesWithoutBenchSwitchToBranch(t *testing.T) {
	b, _ := newBench(t, benchToml)
	plan := Plan{Steps: []Step{{ID: "switch-app:erpnext", Kind: KindSwitchApp, Target: "erpnext", Ref: "version-16"}}}
	f := &run.Fake{}
	f.Register(`^git `, "", 0)
	if err := Apply(context.Background(), f, b, plan, applyOpts(t, &bytes.Buffer{})); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"git --no-optional-locks -C $B/apps/erpnext status --porcelain",
		"git --no-optional-locks -C $B/apps/erpnext ls-remote origin refs/heads/version-16 refs/tags/version-16",
		"git -C $B/apps/erpnext remote set-branches --add origin version-16",
		"git -C $B/apps/erpnext fetch --depth 1 origin version-16",
		"git -C $B/apps/erpnext switch -C version-16 --track origin/version-16",
	}
	if got := lines(f, b.Dir); !slices.Equal(got, want) {
		t.Errorf("calls =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// cancelOn cancels its context when a call's command line contains match,
// and fails that call as a cancelled run does.
type cancelOn struct {
	*run.Fake
	match  string
	cancel context.CancelFunc
}

func (c *cancelOn) Run(ctx context.Context, cmd run.Cmd) error {
	if strings.Contains(strings.Join(append([]string{cmd.Name}, cmd.Args...), " "), c.match) {
		c.cancel()
		return ctx.Err()
	}
	return c.Fake.Run(ctx, cmd)
}

func TestCancelledApplyKeepsTheEarlierRecords(t *testing.T) {
	b, _ := newBench(t, benchToml)
	writeFile(t, filepath.Join(b.appDir("erpnext"), "pyproject.toml"), "")
	plan := Plan{Steps: []Step{
		{ID: "fetch-app:frappe", Kind: KindFetchApp, Target: "frappe", Ref: "version-15"},
		{ID: "fetch-app:erpnext", Kind: KindFetchApp, Target: "erpnext", Ref: "version-15"},
		{ID: "python-install:erpnext", Kind: KindPythonInstall, Target: "erpnext"},
		{ID: "build", Kind: KindBuild},
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := &cancelOn{Fake: &run.Fake{}, match: "uv pip install", cancel: cancel}
	f.Register(`^git clone `, "", 0)
	var progress bytes.Buffer
	err := Apply(ctx, f, b, plan, applyOpts(t, &progress))
	if !errors.Is(err, context.Canceled) || errs.ExitCode(err) != errs.ExitInterrupted {
		t.Fatalf("Apply = %v, want the cancellation", err)
	}
	st := loadState(t, b.Dir)
	if !slices.Equal(st.Apps, []string{"frappe", "erpnext"}) || st.Env != nil {
		t.Errorf("state = %s, want the two fetched apps only", mustJSON(t, st))
	}
	if strings.Contains(progress.String(), "==> build") {
		t.Error("build ran after the cancellation")
	}
}

func TestApplyOfFileStepsLeavesNothingToPlan(t *testing.T) {
	b, tmp := newBench(t, benchToml)
	recorded := satisfy(t, b, tmp)
	if err := state.Update(b.Project.Root, func(st *state.State) error { *st = *recorded; return nil }); err != nil {
		t.Fatal(err)
	}
	l := services.Paths(b.Project.Root, b.Dir)
	for _, p := range []string{
		filepath.Join(b.Project.Root, gitignorePath), b.devboxPath(), l.RedisConf, myCnfLink(l),
		l.Compose, b.commonConfigPath(), b.appsTxtPath(),
	} {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	plan := compute(t, b, loadState(t, b.Dir))
	want := []string{"layout", "devbox", "service-config", "compose", "common-config", "apps-txt"}
	if got := kinds(plan); !slices.Equal(got, want) {
		t.Fatalf("steps = %q, want %q", got, want)
	}
	f := &run.Fake{}
	f.Register(`^devbox install$`, "", 0)
	if err := Apply(context.Background(), f, b, plan, applyOpts(t, &bytes.Buffer{})); err != nil {
		t.Fatal(err)
	}
	f.Verify(t)
	if again := compute(t, b, loadState(t, b.Dir)); !again.Empty() {
		t.Errorf("a second plan holds %q", kinds(again))
	}
}

func TestApplyRefusesAVersionChangePlan(t *testing.T) {
	b, _ := newBench(t, benchToml)
	plan := Plan{VersionChange: &VersionChange{From: "15", To: "16"}}
	err := Apply(context.Background(), &run.Fake{}, b, plan, applyOpts(t, &bytes.Buffer{}))
	if errs.ExitCode(err) != errs.ExitRefused {
		t.Errorf("Apply = %v, want a refusal", err)
	}
}

func TestApplyRunsNoVersionChangeStepInAnOrdinaryPlan(t *testing.T) {
	b, _ := newBench(t, benchToml)
	f := &run.Fake{}
	plan := Plan{Steps: []Step{{ID: "stop-app-services", Kind: KindStopAppServices}}}
	err := Apply(context.Background(), f, b, plan, applyOpts(t, &bytes.Buffer{}))
	if err == nil || !strings.Contains(err.Error(), "runs only as part of a Frappe version change") {
		t.Errorf("Apply = %v, want the step refused", err)
	}
	f.Verify(t)
}

func TestApplyRefusesDatabaseKeysBeforeRunning(t *testing.T) {
	b, _ := newBench(t, strings.Replace(benchToml, "developer_mode = 1", "db_name = \"x\"", 1))
	f := &run.Fake{}
	plan := Plan{Steps: []Step{{ID: "layout", Kind: KindLayout}}}
	err := Apply(context.Background(), f, b, plan, applyOpts(t, &bytes.Buffer{}))
	if errs.ExitCode(err) != errs.ExitUsage {
		t.Fatalf("Apply = %v, want a usage error", err)
	}
	if isDir(filepath.Join(b.Dir, "apps")) {
		t.Error("layout ran")
	}
}

func TestStartDBSetsTheRootPasswordOnAFreshInstall(t *testing.T) {
	b, _ := newBench(t, benchToml+"\n[services.database]\nroot_password = \"s3cret\"\n")
	f := &run.Fake{}
	f.Register(`process-compose version -U -u \S+$`, fakeVersion, 0)
	f.Register(`process-compose up -t=false `, "", 0)
	f.Register(`process-compose process list -o json -U -u \S+$`, fakeDBList, 0)
	f.Register(`/mariadb-admin --no-defaults -S \S+ ping$`, "", 0)
	// The first status fails: root has no password yet.
	f.Register(`/mariadb-admin --no-defaults -S \S+ -u root status$`, "", 1)
	f.Register(`/mariadb-admin --no-defaults -S \S+ -u root password s3cret$`, "", 0)
	plan := Plan{Steps: []Step{{ID: "start-db", Kind: KindStartDB}}}
	err := Apply(context.Background(), f, b, plan, applyOpts(t, &bytes.Buffer{}))
	// The status after setting fails too in this fake, which Apply reports.
	if err == nil || !strings.Contains(err.Error(), "after setting its password") {
		t.Fatalf("Apply = %v", err)
	}
	var pw []string
	for _, c := range f.Calls() {
		if !strings.HasSuffix(c.Name, "/mariadb-admin") {
			continue
		}
		for _, kv := range c.Env {
			if strings.HasPrefix(kv, "MYSQL_PWD=") {
				pw = append(pw, c.Args[len(c.Args)-1]+" "+kv)
			}
		}
	}
	want := []string{"ping MYSQL_PWD=", "status MYSQL_PWD=s3cret", "s3cret MYSQL_PWD=", "status MYSQL_PWD=s3cret"}
	if !slices.Equal(pw, want) {
		t.Errorf("mariadb-admin calls = %q, want %q", pw, want)
	}
}
