package env

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/compose"
	"github.com/gavindsouza/weg/internal/files/procs"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/services"
)

// vcToml is a bench of two cloned apps and two sites, moving to Frappe 16.
// The upstreams and the web port are filled in.
const vcToml = `[frappe]
version = "16"
database = "mariadb"

[apps.frappe]
url = "file://%[1]s/up/frappe"

[apps.erpnext]
url = "file://%[1]s/up/erpnext"

[[sites]]
name = "one.localhost"
default = true
apps = ["frappe", "erpnext"]

[[sites]]
name = "two.localhost"

[services.web]
port = %[2]d
`

// vcStamp is the time every backup of these tests is taken at.
var vcStamp = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// pingServer answers Frappe's ping for every site and records the hosts.
type pingServer struct {
	*httptest.Server
	mu    sync.Mutex
	hosts []string
}

func newPingServer(t *testing.T) *pingServer {
	t.Helper()
	p := &pingServer{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.hosts = append(p.hosts, r.Host)
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"message": "pong"}`))
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *pingServer) port(t *testing.T) int {
	t.Helper()
	_, port, err := net.SplitHostPort(strings.TrimPrefix(p.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func (p *pingServer) pinged() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Compact(slices.Sorted(slices.Values(p.hosts)))
}

// upstream makes an app repository with a version-15 and a version-16
// branch, each holding a pyproject.toml, a package.json and lockfiles,
// and leaves it on version-15. Each file is one comment line naming the
// branch, so the pyproject.toml the install step reads is valid TOML.
func upstream(t *testing.T, dir string) {
	t.Helper()
	for _, f := range []string{"pyproject.toml", "package.json", "yarn.lock", "islands/yarn.lock"} {
		writeFile(t, filepath.Join(dir, f), "# "+f+" 15\n")
	}
	git(t, dir, "init", "-q", "-b", "version-15")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "v15")
	git(t, dir, "checkout", "-q", "-b", "version-16")
	for _, f := range []string{"pyproject.toml", "yarn.lock", "islands/yarn.lock"} {
		writeFile(t, filepath.Join(dir, f), "# "+f+" 16\n")
	}
	git(t, dir, "commit", "-q", "-am", "v16")
	git(t, dir, "checkout", "-q", "version-15")
}

// vcBench builds a bench as a sync on Frappe 15 leaves it, with weg.toml
// asking for 16, and saves its state. It returns the bench, the state and
// the server the sites answer ping on.
func vcBench(t *testing.T) (Bench, *state.State, *pingServer) {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := newPingServer(t)
	apps := []string{"frappe", "erpnext"}
	for _, app := range apps {
		upstream(t, filepath.Join(tmp, "up", app))
	}
	writeFile(t, filepath.Join(tmp, "bench", "weg.toml"), fmt.Sprintf(vcToml, tmp, srv.port(t)))
	b, err := Open(filepath.Join(tmp, "bench"))
	if err != nil {
		t.Fatal(err)
	}
	commits := map[string]string{}
	for _, app := range apps {
		git(t, b.Dir, "clone", "-q", "--depth", "1", "--branch", "version-15", "--single-branch",
			"file://"+filepath.Join(tmp, "up", app), filepath.Join("apps", app))
		commits[app] = git(t, b.appDir(app), "rev-parse", "HEAD")
	}
	writeBenchFiles(t, b)
	st := &state.State{
		Version:  state.Version,
		Frappe:   "15",
		Sites:    []string{"one.localhost", "two.localhost"},
		Apps:     apps,
		SiteApps: map[string][]string{"one.localhost": {"erpnext"}},
		Env: &state.Env{
			Python: "3.11", Installed: commits, NodeInstalled: copyMap(commits), Built: copyMap(commits),
		},
	}
	saveState(t, b, st)
	return b, st, srv
}

// writeBenchFiles writes what a Frappe 15 sync leaves besides the apps.
func writeBenchFiles(t *testing.T, b Bench) {
	t.Helper()
	for _, d := range b.layoutDirs() {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(b.Project.Root, gitignorePath), b.gitignore())
	v15, err := compat.Resolve("15")
	if err != nil {
		t.Fatal(err)
	}
	old := b
	old.Profile = v15
	f, err := desiredDevbox(old)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Save(b.devboxPath()); err != nil {
		t.Fatal(err)
	}
	l := services.Paths(b.Project.Root, b.Dir)
	writeFile(t, l.MariaDBConf, myCnf)
	writeFile(t, l.RedisConf, redisConf(l))
	symlink(t, l.MariaDBConf, myCnfLink(l))
	if err = compose.Write(l.Compose, services.Spec(b.Project.Root, b.Dir, b.Config)); err != nil {
		t.Fatal(err)
	}
	writeJSON(t, b.commonConfigPath(), commonConfig(b))
	writeFile(t, b.appsTxtPath(), appsTxt(b))
	writeFile(t, filepath.Join(b.Dir, "env", "pyvenv.cfg"), "home = /usr/bin\nversion_info = 3.11.9\n")
	writeFile(t, filepath.Join(b.Dir, "env", "bin", "python"), "the v15 interpreter\n")
	writeJSON(t, b.siteConfigPath("one.localhost"), map[string]any{"db_name": "_one"})
	writeJSON(t, b.siteConfigPath("two.localhost"), map[string]any{"db_name": "_two"})
}

func copyMap(m map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

func saveState(t *testing.T, b Bench, st *state.State) {
	t.Helper()
	if err := state.Update(b.Project.Root, func(s *state.State) error { *s = *st; return nil }); err != nil {
		t.Fatal(err)
	}
}

// reopen writes weg.toml again asking for Frappe major to and opens the
// bench again.
func reopen(t *testing.T, b Bench, to string) Bench {
	t.Helper()
	body := fmt.Sprintf(vcToml, filepath.Dir(b.Dir), b.Config.Services.Web.Port)
	writeFile(t, b.Project.Config, strings.Replace(body, `version = "16"`, `version = "`+to+`"`, 1))
	nb, err := Open(b.Dir)
	if err != nil {
		t.Fatal(err)
	}
	return nb
}

// vcRunner runs git for real, with the host configuration shut out, and
// fakes every other tool: uv venv writes a pyvenv.cfg, Frappe's backup
// writes its three files, and process-compose lists the bench's processes,
// each running until it is stopped. Every call is recorded as line renders
// it, and hook, when set, can fail or cancel one.
type vcRunner struct {
	*run.Fake
	bench string
	mu    sync.Mutex
	calls []string
	// stopped names the processes process stop stopped.
	stopped map[string]bool
	names   []string
	hook    func(line string) error
}

func newVCRunner(b Bench) *vcRunner {
	f := &run.Fake{}
	f.Register(`process-compose version -U -u \S+$`, fakeVersion, 0)
	f.Register(`.`, "", 0)
	names := slices.Concat(services.DatabaseServices(), services.AppServices(b.Config))
	return &vcRunner{Fake: f, bench: b.Dir, stopped: map[string]bool{}, names: names}
}

func (v *vcRunner) Run(ctx context.Context, c run.Cmd) error {
	_, err := v.do(ctx, c, false)
	return err
}

func (v *vcRunner) Output(ctx context.Context, c run.Cmd) ([]byte, error) {
	return v.do(ctx, c, true)
}

func (v *vcRunner) do(ctx context.Context, c run.Cmd, output bool) ([]byte, error) {
	l := line(c, v.bench)
	v.mu.Lock()
	v.calls = append(v.calls, l)
	hook := v.hook
	v.mu.Unlock()
	if hook != nil {
		if err := hook(l); err != nil {
			return nil, err
		}
	}
	switch {
	case c.Name == "git":
		c.Env = append(os.Environ(), gitEnv...)
		if output {
			return run.Exec{}.Output(ctx, c)
		}
		return nil, run.Exec{}.Run(ctx, c)
	case strings.Contains(l, " uv venv "):
		// devbox's python plugin makes a plain venv at env/ first.
		if err := pluginVenv(v.bench); err != nil {
			return nil, err
		}
		return nil, fakeVenv(c.Args)
	case strings.Contains(l, " backup --with-files --backup-path="):
		return nil, writeBackupFiles(c)
	case strings.Contains(l, "process-compose process list"):
		return v.list()
	case strings.Contains(l, "process-compose process stop "), strings.Contains(l, "process-compose process start "):
		v.mark(c.Args)
	}
	if output {
		return v.Fake.Output(ctx, c)
	}
	return nil, v.Fake.Run(ctx, c)
}

// mark records a process stop or start.
func (v *vcRunner) mark(args []string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	i := slices.Index(args, "process")
	stop := args[i+1] == "stop"
	for _, a := range args[i+2:] {
		if a == "-U" {
			break
		}
		v.stopped[a] = stop
	}
}

func (v *vcRunner) list() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	ps := make([]services.Proc, len(v.names))
	for i, name := range v.names {
		ps[i] = services.Proc{Name: name, Status: services.StateRunning, Pid: 1<<30 + 100 + i}
		if v.stopped[name] {
			ps[i] = services.Proc{Name: name, Status: services.StateStopped}
		}
	}
	return json.Marshal(ps)
}

func (v *vcRunner) lines() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]string(nil), v.calls...)
}

// fakeVenv makes the environment uv venv <dir> --python <py> would. Like
// uv, it refuses a directory that holds one already unless --clear is
// given.
func fakeVenv(args []string) error {
	i := slices.Index(args, "venv")
	j := slices.Index(args, "--python")
	if i < 0 || j < 0 || i+1 >= len(args) || j+1 >= len(args) {
		return fmt.Errorf("fake uv: %q", args)
	}
	dir, py := args[i+1], args[j+1]
	if _, err := os.Stat(filepath.Join(dir, "pyvenv.cfg")); err == nil && !slices.Contains(args, "--clear") {
		return fmt.Errorf("fake uv: a virtual environment already exists at %s", dir)
	}
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "pyvenv.cfg"), []byte("version_info = "+py+".1\n"), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "bin", "python"), []byte("python "+py+"\n"), 0o644)
}

// pluginVenv makes the venv devbox's python plugin makes at VENV_DIR, which
// is env/, when a devbox run starts without one: the devbox Python's.
func pluginVenv(bench string) error {
	dir := filepath.Join(bench, "env")
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "pyvenv.cfg"), []byte("version_info = 3.0.0\n"), 0o644)
}

// writeBackupFiles writes the three files Frappe's backup writes.
func writeBackupFiles(c run.Cmd) error {
	args := frappeArgs(c)
	site := args[slices.Index(args, "--site")+1]
	var dir string
	for _, a := range args {
		if d, ok := strings.CutPrefix(a, "--backup-path="); ok {
			dir = d
		}
	}
	for _, suffix := range []string{"database.sql.gz", "files.tar", "private-files.tar"} {
		path := filepath.Join(dir, "20260102_030405-"+strings.ReplaceAll(site, ".", "_")+"-"+suffix)
		if err := os.WriteFile(path, []byte(site+"\n"), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// frappeArgs returns the bench_helper arguments a helper call carries.
func frappeArgs(c run.Cmd) []string {
	for _, kv := range c.Env {
		if v, ok := strings.CutPrefix(kv, "WEG_FRAPPE_ARGV="); ok {
			var args []string
			if json.Unmarshal([]byte(v), &args) == nil {
				return args
			}
		}
	}
	return nil
}

func vcOpts(t *testing.T, buf *bytes.Buffer) ApplyOptions {
	t.Helper()
	opts := applyOpts(t, buf)
	opts.Now = func() time.Time { return vcStamp }
	return opts
}

// headings returns the steps a run started, from its progress.
func headings(progress string) []string {
	var out []string
	for _, l := range strings.Split(progress, "\n") {
		if h, ok := strings.CutPrefix(l, "==> "); ok {
			out = append(out, h)
		}
	}
	return out
}

func TestVersionChangeRunsEveryStepInOrder(t *testing.T) {
	b, st, srv := vcBench(t)
	v := newVCRunner(b)
	var progress bytes.Buffer
	if err := ApplyVersionChange(context.Background(), v, b, st, vcOpts(t, &progress)); err != nil {
		t.Fatalf("ApplyVersionChange: %v\n%s", err, progress.String())
	}
	wantSteps := []string{
		"stop-app-services", "backup one.localhost", "backup two.localhost", "switch frappe", "switch erpnext",
		"python-env", "node frappe", "node erpnext", "build", "check-services",
		"migrate one.localhost", "migrate two.localhost", "start",
	}
	if got := headings(progress.String()); !slices.Equal(got, wantSteps) {
		t.Errorf("steps = %q, want %q", got, wantSteps)
	}
	checkForwardCalls(t, v.lines())
	if hosts := srv.pinged(); !slices.Equal(hosts, []string{"one.localhost", "two.localhost"}) {
		t.Errorf("pinged %q, want both sites", hosts)
	}
	after := loadState(t, b.Dir)
	checkCompleted(t, b, st, after)
	if again := compute(t, b, after); !again.Empty() {
		t.Errorf("a sync after the change plans %q, version change %+v", kinds(again), again.VersionChange)
	}
}

// checkForwardCalls checks the argv of the change's tools and their order.
func checkForwardCalls(t *testing.T, got []string) {
	t.Helper()
	backups := "$B/.weg/backups/%s/20260102T030405Z"
	inApp := func(app string, args ...string) string {
		return "git -C $B/apps/" + app + " " + strings.Join(args, " ")
	}
	wantSeq := []string{
		"[devbox] bench frappe --site one.localhost backup --with-files --backup-path=" +
			fmt.Sprintf(backups, "one.localhost"),
		"[devbox] bench frappe --site two.localhost backup --with-files --backup-path=" +
			fmt.Sprintf(backups, "two.localhost"),
		inApp("frappe", "remote set-branches --add origin version-16"),
		inApp("frappe", "fetch --depth 1 origin version-16"),
		inApp("frappe", "switch -C version-16 --track origin/version-16"),
		inApp("erpnext", "remote set-branches --add origin version-16"),
		inApp("erpnext", "fetch --depth 1 origin version-16"),
		inApp("erpnext", "switch -C version-16 --track origin/version-16"),
		"$B: devbox install",
		"$B: devbox run -c $B -- uv venv $B/env --python 3.14 --seed --link-mode=copy --clear",
		"[devbox] exec $B: uv pip install --python env/bin/python -e apps/frappe",
		"[devbox] exec $B: uv pip install --python env/bin/python -e apps/erpnext",
		"[devbox] exec $B/apps/frappe: yarn install",
		"[devbox] exec $B/apps/erpnext: yarn install",
		"[devbox] bench frappe build",
		"[devbox] bench frappe --site one.localhost migrate",
		"[devbox] bench frappe --site two.localhost migrate",
	}
	if missing := notInOrder(got, wantSeq); missing != "" {
		t.Errorf("%q not run in order; calls:\n%s", missing, strings.Join(got, "\n"))
	}
	for _, l := range got {
		if strings.Contains(l, "migrate-env") || strings.Contains(l, "switch-to-branch") {
			t.Errorf("ran %q", l)
		}
	}
}

// checkCompleted checks the state a completed change from before leaves.
func checkCompleted(t *testing.T, b Bench, before, after *state.State) {
	t.Helper()
	vc := after.VersionChange
	if after.Frappe != "16" || vc == nil || !vc.Completed || vc.Done != nil || vc.From != "15" || vc.To != "16" {
		t.Fatalf("state after the change: frappe %q, version change %+v", after.Frappe, vc)
	}
	for _, app := range []string{"frappe", "erpnext"} {
		if ref := vc.Apps[app]; ref.Branch != "version-15" || ref.Commit != before.Env.Installed[app] {
			t.Errorf("recorded %s at %+v, want version-15 at %s", app, ref, before.Env.Installed[app])
		}
	}
	for _, site := range []string{"one.localhost", "two.localhost"} {
		if bk := vc.Backups[site]; bk.Dir != ".weg/backups/"+site+"/20260102T030405Z" || bk.SiteConfig == "" {
			t.Errorf("backup of %s = %+v", site, bk)
		}
	}
	if have, _ := venvPython(filepath.Join(b.Dir, "env.15", "pyvenv.cfg")); have != "3.11" {
		t.Errorf("env.15 holds Python %q, want the old 3.11 environment", have)
	}
}

func TestVersionChangeStopsOnlyTheAppServices(t *testing.T) {
	b, st, _ := vcBench(t)
	// process-compose runs and answers on the recorded socket.
	sock := filepath.Join(shortTmp(t), "pc.sock")
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	if err = procs.Update(b.Project.Root, func(rec *procs.Record) error { rec.Socket = sock; return nil }); err != nil {
		t.Fatal(err)
	}
	v := newVCRunner(b)
	var progress bytes.Buffer
	if err = ApplyVersionChange(context.Background(), v, b, st, vcOpts(t, &progress)); err != nil {
		t.Fatalf("ApplyVersionChange: %v\n%s", err, progress.String())
	}
	var stops, starts []string
	for _, l := range v.lines() {
		if strings.Contains(l, "process-compose down") || strings.Contains(l, "process-compose up") {
			t.Errorf("ran %q; the daemon and the databases must stay up", l)
		}
		if _, rest, ok := strings.Cut(l, "process-compose process stop "); ok {
			stops = append(stops, rest)
		}
		if _, rest, ok := strings.Cut(l, "process-compose process start "); ok {
			starts = append(starts, rest)
		}
	}
	wantStop := []string{"web socketio worker scheduler watch -U -u " + sock}
	if !slices.Equal(stops, wantStop) {
		t.Errorf("stops = %q, want %q", stops, wantStop)
	}
	for _, s := range slices.Concat(stops, starts) {
		if strings.Contains(s, "mariadb") || strings.Contains(s, "redis") {
			t.Errorf("a database was stopped or restarted: %q", s)
		}
	}
	if len(starts) != 5 {
		t.Errorf("starts = %q, want one per app service", starts)
	}
	const stopping = "Stopping web, socketio, worker, scheduler, watch; MariaDB and Redis stay up"
	if !strings.Contains(progress.String(), stopping) {
		t.Errorf("progress:\n%s", progress.String())
	}
}

// The new version's processes, the asset watcher among them, write into
// the code going back moves, so going back stops them first and starts
// none; MariaDB and Redis stay up.
func TestGoingBackStopsTheAppServices(t *testing.T) {
	b, st, _ := completedChange(t)
	sock := filepath.Join(shortTmp(t), "pc.sock")
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	if err = procs.Update(b.Project.Root, func(rec *procs.Record) error { rec.Socket = sock; return nil }); err != nil {
		t.Fatal(err)
	}
	v := newVCRunner(b)
	var progress bytes.Buffer
	if err = ApplyVersionChange(context.Background(), v, b, st, vcOpts(t, &progress)); err != nil {
		t.Fatalf("going back: %v\n%s", err, progress.String())
	}
	var stops []string
	for _, l := range v.lines() {
		if strings.Contains(l, "process-compose down") || strings.Contains(l, "process-compose up") ||
			strings.Contains(l, "process-compose process start ") {
			t.Errorf("going back ran %q", l)
		}
		if _, rest, ok := strings.Cut(l, "process-compose process stop "); ok {
			stops = append(stops, rest)
		}
	}
	if want := []string{"web socketio worker scheduler watch -U -u " + sock}; !slices.Equal(stops, want) {
		t.Errorf("stops = %q, want %q", stops, want)
	}
	if got := loadState(t, b.Dir).VersionChange.Apps; mustJSON(t, got) != mustJSON(t, st.VersionChange.Apps) {
		t.Errorf("going back replaced the recorded apps: %s", mustJSON(t, got))
	}
}

// shortTmp returns a directory short enough to hold a socket.
func shortTmp(t *testing.T) string {
	t.Helper()
	dir := fmt.Sprintf("/tmp/wvc-%d-%d", os.Getpid(), runtimeDirs.Add(1))
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestVersionChangeResumesAtTheStepThatStopped(t *testing.T) {
	t.Run("failure", func(t *testing.T) {
		_ = resumeAfterStop(t, func(context.CancelFunc) error { return &run.ExitError{Name: "python", Code: 1} })
	})
	t.Run("cancellation", func(t *testing.T) {
		err := resumeAfterStop(t, func(cancel context.CancelFunc) error { cancel(); return context.Canceled })
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want the cancellation", err)
		}
	})
}

// resumeAfterStop runs a change whose migrate of two.localhost stop ends,
// checks what it recorded, reruns it and checks that the rerun starts at
// that step, takes no backup again and completes. It returns the first
// run's error.
func resumeAfterStop(t *testing.T, stop func(context.CancelFunc) error) error {
	t.Helper()
	b, st, _ := vcBench(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	v := newVCRunner(b)
	v.hook = func(l string) error {
		if l == "[devbox] bench frappe --site two.localhost migrate" {
			return stop(cancel)
		}
		return nil
	}
	var progress bytes.Buffer
	stopErr := ApplyVersionChange(ctx, v, b, st, vcOpts(t, &progress))
	if stopErr == nil {
		t.Fatal("the change succeeded with migrate of two.localhost stopped")
	}
	mid := loadState(t, b.Dir)
	done := mid.VersionChange.Done
	if done[len(done)-1] != "migrate:one.localhost" || mid.Frappe != "15" || mid.VersionChange.Completed {
		t.Fatalf("after the stop: frappe %q, done %q", mid.Frappe, done)
	}

	again := newVCRunner(b)
	progress.Reset()
	if err := ApplyVersionChange(context.Background(), again, b, mid, vcOpts(t, &progress)); err != nil {
		t.Fatalf("rerun: %v\n%s", err, progress.String())
	}
	if got := headings(progress.String()); !slices.Equal(got, []string{"migrate two.localhost", "start"}) {
		t.Errorf("the rerun ran %q, want it to start at migrate two.localhost", got)
	}
	for _, l := range again.lines() {
		if strings.Contains(l, " backup ") || strings.Contains(l, "one.localhost migrate") {
			t.Errorf("the rerun ran %q again", l)
		}
	}
	final := loadState(t, b.Dir)
	if final.Frappe != "16" || !final.VersionChange.Completed {
		t.Errorf("after the rerun: frappe %q, %+v", final.Frappe, final.VersionChange)
	}
	if g, w := mustJSON(t, final.VersionChange.Backups), mustJSON(t, mid.VersionChange.Backups); g != w {
		t.Errorf("backups changed on the rerun:\n%s\nwant\n%s", g, w)
	}
	return stopErr
}

func TestVersionChangeNeverTakesARecordedBackupAgain(t *testing.T) {
	b, st, _ := vcBench(t)
	kept := state.Backup{
		Dir: ".weg/backups/one.localhost/20250101T000000Z", Database: ".weg/backups/one.localhost/20250101T000000Z/x.sql.gz",
		SiteConfig: ".weg/backups/one.localhost/20250101T000000Z/site_config.json",
	}
	writeFile(t, filepath.Join(b.Dir, kept.Database), "dump\n")
	writeFile(t, filepath.Join(b.Dir, kept.SiteConfig), "{}\n")
	st.VersionChange = &state.VersionChange{
		From: "15", To: "16", Done: []string{"stop-app-services"},
		Backups: map[string]state.Backup{"one.localhost": kept},
	}
	saveState(t, b, st)
	v := newVCRunner(b)
	errStop := errors.New("stopped here")
	v.hook = func(l string) error {
		if strings.Contains(l, "remote set-branches") {
			return errStop
		}
		return nil
	}
	var progress bytes.Buffer
	if err := ApplyVersionChange(context.Background(), v, b, st, vcOpts(t, &progress)); !errors.Is(err, errStop) {
		t.Fatalf("ApplyVersionChange = %v", err)
	}
	var backups []string
	for _, l := range v.lines() {
		if strings.Contains(l, " backup ") {
			backups = append(backups, l)
		}
	}
	if len(backups) != 1 || !strings.Contains(backups[0], "--site two.localhost") {
		t.Errorf("backups taken = %q, want only two.localhost's", backups)
	}
	if got := loadState(t, b.Dir).VersionChange.Backups["one.localhost"]; got != kept {
		t.Errorf("the recorded backup became %+v", got)
	}
}

// A recorded backup whose files are gone is no backup: the resumed
// change takes it again rather than keeping a record nothing backs.
func TestVersionChangeTakesARecordedBackupAgainWhenItsFilesAreGone(t *testing.T) {
	b, st, _ := vcBench(t)
	gone := state.Backup{
		Dir: ".weg/backups/one.localhost/20250101T000000Z", Database: ".weg/backups/one.localhost/20250101T000000Z/x.sql.gz",
		SiteConfig: ".weg/backups/one.localhost/20250101T000000Z/site_config.json",
	}
	st.VersionChange = &state.VersionChange{
		From: "15", To: "16", Done: []string{"stop-app-services"},
		Backups: map[string]state.Backup{"one.localhost": gone},
	}
	saveState(t, b, st)
	v := newVCRunner(b)
	errStop := errors.New("stopped here")
	v.hook = func(l string) error {
		if strings.Contains(l, "remote set-branches") {
			return errStop
		}
		return nil
	}
	if err := ApplyVersionChange(context.Background(), v, b, st, vcOpts(t, &bytes.Buffer{})); !errors.Is(err, errStop) {
		t.Fatalf("ApplyVersionChange = %v", err)
	}
	var taken int
	for _, l := range v.lines() {
		if strings.Contains(l, " backup ") && strings.Contains(l, "--site one.localhost") {
			taken++
		}
	}
	if taken != 1 {
		t.Errorf("one.localhost's backup was taken %d times, want once", taken)
	}
	if got := loadState(t, b.Dir).VersionChange.Backups["one.localhost"]; got == gone {
		t.Errorf("the recorded backup is still the missing %+v", got)
	}
}

func TestNodeStepChecksOutRewrittenLockfilesOnly(t *testing.T) {
	for _, tt := range []struct {
		name    string
		touch   []string
		wantErr bool
	}{
		{"lockfiles", []string{"yarn.lock", "islands/yarn.lock"}, false},
		{"another file", []string{"islands/yarn.lock", "package.json"}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b, st, _ := vcBench(t)
			v := newVCRunner(b)
			v.hook = func(l string) error {
				if l == "[devbox] exec $B/apps/frappe: yarn install" {
					for _, f := range tt.touch {
						writeFile(t, filepath.Join(b.appDir("frappe"), f), "rewritten\n")
					}
				}
				return nil
			}
			var progress bytes.Buffer
			err := ApplyVersionChange(context.Background(), v, b, st, vcOpts(t, &progress))
			status := git(t, b.appDir("frappe"), "status", "--porcelain")
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("ApplyVersionChange: %v", err)
				}
				if status != "" {
					t.Errorf("apps/frappe after the step:\n%s", status)
				}
				if !strings.Contains(progress.String(), "yarn install rewrote: islands/yarn.lock, yarn.lock") {
					t.Errorf("the checkout was not logged:\n%s", progress.String())
				}
				return
			}
			if errs.ExitCode(err) != errs.ExitFailure || !strings.Contains(err.Error(), "package.json") {
				t.Fatalf("ApplyVersionChange = %v, want the step failed naming package.json", err)
			}
			done := loadState(t, b.Dir).VersionChange.Done
			if done[len(done)-1] != "python-env" {
				t.Errorf("done = %q, want it to end before node:frappe", done)
			}
			if !strings.Contains(status, "package.json") {
				t.Errorf("the other change was touched:\n%s", status)
			}
		})
	}
}

// completedChange runs the change to 16 on a new bench and returns the
// bench, now asking for 15 again, and its state.
func completedChange(t *testing.T) (Bench, *state.State, *pingServer) {
	t.Helper()
	b, st, srv := vcBench(t)
	if err := ApplyVersionChange(context.Background(), newVCRunner(b), b, st, vcOpts(t, &bytes.Buffer{})); err != nil {
		t.Fatal(err)
	}
	return reopen(t, b, "15"), loadState(t, b.Dir), srv
}

func TestGoingBackRefusesWithoutAWayBack(t *testing.T) {
	b, st, _ := completedChange(t)
	for _, tt := range []struct {
		name string
		edit func(*state.State)
		code string
		want string
	}{
		{
			"a site without a backup", func(s *state.State) { delete(s.VersionChange.Backups, "two.localhost") },
			errs.CodeNoBackup, "took no backup of two.localhost",
		},
		{
			"no completed change", func(s *state.State) { s.VersionChange.Completed = false },
			errs.CodeChangeUnfinished, "stopped part way",
		},
		{
			"no record", func(s *state.State) { s.VersionChange = nil },
			errs.CodeUnsupportedVersion, "Frappe does not migrate a database down",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var copied state.State
			if err := json.Unmarshal([]byte(mustJSON(t, st)), &copied); err != nil {
				t.Fatal(err)
			}
			tt.edit(&copied)
			v := newVCRunner(b)
			err := ApplyVersionChange(context.Background(), v, b, &copied, vcOpts(t, &bytes.Buffer{}))
			var e *errs.Error
			if !errors.As(err, &e) || e.Exit != errs.ExitRefused || e.Code != tt.code || !strings.Contains(e.Message, tt.want) {
				t.Fatalf("ApplyVersionChange = %v, want a %s refusal saying %q", err, tt.code, tt.want)
			}
			if calls := v.lines(); len(calls) != 0 {
				t.Errorf("a refused change ran %q", calls)
			}
		})
	}
}

// snapshotEnv records env/ and whether env.15 exists, and returns the
// check that neither changed.
func snapshotEnv(t *testing.T, b Bench) func() {
	t.Helper()
	cfg := filepath.Join(b.Dir, "env", "pyvenv.cfg")
	before, _ := os.ReadFile(cfg)
	_, oldBefore := os.Stat(filepath.Join(b.Dir, "env.15"))
	return func() {
		t.Helper()
		after, _ := os.ReadFile(cfg)
		_, oldAfter := os.Stat(filepath.Join(b.Dir, "env.15"))
		if !bytes.Equal(before, after) || (oldBefore == nil) != (oldAfter == nil) {
			t.Errorf("env/ moved: pyvenv.cfg %q -> %q, env.15 %v -> %v", before, after, oldBefore, oldAfter)
		}
	}
}

// Going back trusts a recorded backup only while its files exist: a user
// who removed the backups cannot go back, and nothing moves before the
// refusal, whether the change completed or stopped part way.
func TestGoingBackRefusesWhenTheBackupFilesAreGone(t *testing.T) {
	completed := func(t *testing.T) (Bench, *state.State) {
		t.Helper()
		b, st, _ := completedChange(t)
		return b, st
	}
	stopped := func(t *testing.T) (Bench, *state.State) {
		t.Helper()
		b, mid := stoppedChange(t)
		return reopen(t, b, "15"), mid
	}
	for name, start := range map[string]func(*testing.T) (Bench, *state.State){
		"completed change": completed, "stopped change": stopped,
	} {
		t.Run(name, func(t *testing.T) {
			b, st := start(t)
			if err := os.RemoveAll(filepath.Join(b.Dir, ".weg", "backups")); err != nil {
				t.Fatal(err)
			}
			page := filepath.Join(b.appDir("erpnext"), "www", "banking.html")
			writeFile(t, page, "v16 page\n")
			heads := map[string]string{}
			for app := range st.VersionChange.Apps {
				heads[app] = git(t, b.appDir(app), "rev-parse", "HEAD")
			}
			envUnmoved := snapshotEnv(t, b)
			v := newVCRunner(b)
			err := ApplyVersionChange(context.Background(), v, b, st, vcOpts(t, &bytes.Buffer{}))
			var e *errs.Error
			if !errors.As(err, &e) || e.Exit != errs.ExitRefused || e.Code != errs.CodeNoBackup ||
				!strings.Contains(e.Message, "missing") || !strings.Contains(e.Message, filepath.Join(".weg", "backups")) {
				t.Fatalf("ApplyVersionChange = %v, want a %s refusal naming the missing backup files", err, errs.CodeNoBackup)
			}
			if calls := v.lines(); len(calls) != 0 {
				t.Errorf("a refused change ran %q", calls)
			}
			if _, serr := os.Stat(page); serr != nil {
				t.Errorf("git clean removed the untracked page: %v", serr)
			}
			for app, head := range heads {
				if now := git(t, b.appDir(app), "rev-parse", "HEAD"); now != head {
					t.Errorf("apps/%s moved from %s to %s", app, head, now)
				}
			}
			envUnmoved()
			if left := loadState(t, b.Dir).VersionChange.AwaitingRestore; left != nil {
				t.Errorf("awaiting restore = %q, want unset", left)
			}
		})
	}
}

func TestGoingBackRestoresAndFinishes(t *testing.T) {
	b, st, srv := completedChange(t)
	backups := st.VersionChange.Backups
	goBack(t, b, st)
	mid := loadState(t, b.Dir)
	if !slices.Equal(mid.VersionChange.AwaitingRestore, []string{"one.localhost", "two.localhost"}) {
		t.Fatalf("awaiting restore = %q", mid.VersionChange.AwaitingRestore)
	}
	// Nothing starts while a site awaits restore.
	blocked := newVCRunner(b)
	err := ApplyVersionChange(context.Background(), blocked, b, mid, vcOpts(t, &bytes.Buffer{}))
	if !isRefusal(err, errs.CodeAwaitingRestore) || !strings.Contains(err.Error(), RestoreCommand("two.localhost")) {
		t.Fatalf("a sync awaiting restore = %v, want an awaiting_restore refusal", err)
	}
	if calls := blocked.lines(); len(calls) != 0 {
		t.Errorf("a sync awaiting restore ran %q", calls)
	}
	restoreSites(t, b, backups)

	finish := newVCRunner(b)
	var progress bytes.Buffer
	if err = ApplyVersionChange(context.Background(), finish, b, loadState(t, b.Dir), vcOpts(t, &progress)); err != nil {
		t.Fatalf("finishing: %v\n%s", err, progress.String())
	}
	if got := headings(progress.String()); !slices.Equal(got, []string{"build", "start"}) {
		t.Errorf("finishing ran %q, want build and start", got)
	}
	final := loadState(t, b.Dir)
	if final.VersionChange != nil || final.Frappe != "15" {
		t.Fatalf("after going back: frappe %q, version change %+v", final.Frappe, final.VersionChange)
	}
	if hosts := srv.pinged(); !slices.Equal(hosts, []string{"one.localhost", "two.localhost"}) {
		t.Errorf("pinged %q", hosts)
	}
	if again := compute(t, b, final); !again.Empty() {
		t.Errorf("a sync after going back plans %q, version change %+v", kinds(again), again.VersionChange)
	}
}

// goBack leaves what v16 leaves in a bench, runs going back and checks
// the code, the environment and the notes it leaves.
func goBack(t *testing.T, b Bench, st *state.State) {
	t.Helper()
	// An untracked page, a rewritten nested lockfile and the Flow server.
	writeFile(t, filepath.Join(b.appDir("erpnext"), "www", "banking.html"), "v16 page\n")
	writeFile(t, filepath.Join(b.appDir("erpnext"), "islands", "yarn.lock"), "rewritten by v16\n")
	writeFile(t, filepath.Join(b.Frappe.SitesDir(), "flow-server", "server.js"), "flow\n")
	v := newVCRunner(b)
	var progress bytes.Buffer
	if err := ApplyVersionChange(context.Background(), v, b, st, vcOpts(t, &progress)); err != nil {
		t.Fatalf("going back: %v\n%s", err, progress.String())
	}
	want := []string{
		"stop-app-services", "switch-back frappe", "switch-back erpnext", "python-env", "node frappe",
		"node erpnext", "remove-flow-server", "await-restore",
	}
	if got := headings(progress.String()); !slices.Equal(got, want) {
		t.Errorf("steps = %q, want %q", got, want)
	}
	for _, l := range v.lines() {
		if strings.Contains(l, " migrate") || strings.Contains(l, " uv venv ") {
			t.Errorf("going back ran %q", l)
		}
	}

	for app, ref := range st.VersionChange.Apps {
		checkApp(t, b, app, ref)
	}
	text := progress.String()
	if !strings.Contains(text, "Would remove www/") {
		t.Errorf("the clean was not listed first:\n%s", text)
	}
	if exists(filepath.Join(b.Frappe.SitesDir(), "flow-server")) {
		t.Error("sites/flow-server is still there")
	}
	if data, _ := os.ReadFile(filepath.Join(b.Dir, "env", "bin", "python")); string(data) != "the v15 interpreter\n" {
		t.Errorf("env/ is not the environment set aside: %q", data)
	}
	if have, _ := venvPython(filepath.Join(b.Dir, "env.16", "pyvenv.cfg")); have != "3.14" {
		t.Errorf("env.16 holds Python %q", have)
	}
	for _, site := range []string{"one.localhost", "two.localhost"} {
		if !strings.Contains(text, RestoreCommand(site)) {
			t.Errorf("the notes do not name %q:\n%s", RestoreCommand(site), text)
		}
	}
}

// checkApp checks that app is back on ref with a clean tree.
func checkApp(t *testing.T, b Bench, app string, ref state.AppRef) {
	t.Helper()
	if head := git(t, b.appDir(app), "rev-parse", "HEAD"); head != ref.Commit {
		t.Errorf("apps/%s is at %s, want %s", app, head, ref.Commit)
	}
	if on := git(t, b.appDir(app), "symbolic-ref", "--short", "HEAD"); on != ref.Branch {
		t.Errorf("apps/%s is on %s, want %s", app, on, ref.Branch)
	}
	if status := git(t, b.appDir(app), "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Errorf("apps/%s is not clean:\n%s", app, status)
	}
}

// restoreSites restores every site from the change's backups and checks
// that each gets its saved site_config.json back.
func restoreSites(t *testing.T, b Bench, backups map[string]state.Backup) {
	t.Helper()
	restorer := newVCRunner(b)
	for _, site := range []string{"one.localhost", "two.localhost"} {
		// The site's config as v16 migrate left it.
		writeJSON(t, b.siteConfigPath(site), map[string]any{"db_name": "_x", "flow_server_secret": "s"})
		if err := RestoreFromVersionChange(context.Background(), restorer, b, site, vcOpts(t, &bytes.Buffer{})); err != nil {
			t.Fatalf("restore %s: %v", site, err)
		}
		saved, rerr := os.ReadFile(filepath.Join(b.Dir, backups[site].SiteConfig))
		have, cerr := os.ReadFile(b.siteConfigPath(site))
		if rerr != nil || cerr != nil || !bytes.Equal(saved, have) {
			t.Errorf("%s's site_config.json is not the saved one: %s vs %s", site, have, saved)
		}
	}
	argv := "[devbox] bench frappe --site one.localhost restore $B/" + backups["one.localhost"].Database
	if !slices.ContainsFunc(restorer.lines(), func(l string) bool { return strings.HasPrefix(l, argv) }) {
		t.Errorf("no %q in:\n%s", argv, strings.Join(restorer.lines(), "\n"))
	}
	if left := loadState(t, b.Dir).VersionChange.AwaitingRestore; left != nil {
		t.Errorf("still awaiting restore: %q", left)
	}
}

func isRefusal(err error, code string) bool {
	var e *errs.Error
	return errors.As(err, &e) && e.Exit == errs.ExitRefused && e.Code == code
}

func TestGoingBackPlansFromTheCompletedRecord(t *testing.T) {
	b, st, _ := completedChange(t)
	plan := compute(t, b, st)
	vc := plan.VersionChange
	if vc == nil || !vc.Back || vc.From != "16" || vc.To != "15" || vc.Restoring {
		t.Fatalf("version change = %+v", vc)
	}
	var text bytes.Buffer
	if err := plan.RenderText(&text, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text.String(), "Frappe version change 16 -> 15 (going back):") {
		t.Errorf("plan text:\n%s", text.String())
	}
	st.VersionChange.Done = []string{"switch-back:frappe", "await-restore"}
	st.VersionChange.AwaitingRestore = []string{"two.localhost"}
	vc = compute(t, b, st).VersionChange
	if !vc.Restoring || !slices.Equal(stepIDs(vc.Steps), []string{"build", "start"}) ||
		!slices.Equal(vc.AwaitingRestore, []string{"two.localhost"}) {
		t.Errorf("restoring plan = %+v", vc)
	}
}

// stoppedChange runs a change whose migrate of two.localhost fails and
// returns the bench and the state it leaves.
func stoppedChange(t *testing.T) (Bench, *state.State) {
	t.Helper()
	return stoppedAt(t, "[devbox] bench frappe --site two.localhost migrate")
}

// stoppedAt runs a change whose first command line starting with prefix
// fails and returns the bench and the state it leaves.
func stoppedAt(t *testing.T, prefix string) (Bench, *state.State) {
	t.Helper()
	b, st, _ := vcBench(t)
	v := newVCRunner(b)
	v.hook = func(l string) error {
		if strings.HasPrefix(l, prefix) {
			return &run.ExitError{Name: "python", Code: 1}
		}
		return nil
	}
	if err := ApplyVersionChange(context.Background(), v, b, st, vcOpts(t, &bytes.Buffer{})); err == nil {
		t.Fatalf("the change succeeded with %q failing", prefix)
	}
	return b, loadState(t, b.Dir)
}

// A change that stopped before it backed up every site cannot go back,
// so every plan but its own is refused. Once every site is backed up,
// going back is planned instead (TestGoingBackFromAStoppedChange).
func TestAStoppedChangeRefusesEveryPlanButItsOwn(t *testing.T) {
	b, mid := stoppedAt(t, "[devbox] bench frappe --site two.localhost backup ")
	if mid.Frappe != "15" || mid.VersionChange.Completed {
		t.Fatalf("after the stop: frappe %q, %+v", mid.Frappe, mid.VersionChange)
	}
	back := reopen(t, b, "15")
	for name, fn := range map[string]func(context.Context, run.Runner, Bench, *state.State) (Plan, error){
		"sync": Compute, "sync --update": ComputeUpdate,
	} {
		g := &isolatedGit{Runner: run.Exec{}}
		_, err := fn(context.Background(), g, back, mid)
		if !isRefusal(err, errs.CodeChangeUnfinished) {
			t.Fatalf("%s with weg.toml back on 15 = %v, want a %s refusal", name, err, errs.CodeChangeUnfinished)
		}
		for _, want := range []string{
			"after backup:one.localhost", "back to 16 and run weg sync --allow-version-change",
			mid.VersionChange.Backups["one.localhost"].Dir,
		} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: the refusal does not say %q:\n%s", name, want, err)
			}
		}
		if len(g.calls) != 0 {
			t.Errorf("%s: a refused plan ran %q", name, g.calls)
		}
	}
	if err := ApplyVersionChange(context.Background(), newVCRunner(b), back, mid, vcOpts(t, &bytes.Buffer{})); err == nil {
		t.Error("ApplyVersionChange ran with weg.toml back on 15")
	}
	if after := loadState(t, b.Dir); mustJSON(t, after) != mustJSON(t, mid) {
		t.Errorf("a refused plan changed the state:\n%s\nwant\n%s", mustJSON(t, after), mustJSON(t, mid))
	}
	vc := compute(t, reopen(t, b, "16"), mid).VersionChange
	if vc == nil || len(vc.Steps) == 0 || vc.Steps[0].ID != "backup:two.localhost" {
		t.Errorf("weg.toml on 16 again plans %+v, want the rest of the change", vc)
	}
}

// A change whose migrate fails every time can go back once it has backed
// up every site: the code, the environment and the sites return to the
// old version from what the change recorded, as after a completed change.
func TestGoingBackFromAStoppedChange(t *testing.T) {
	b, mid := stoppedChange(t)
	backups := mid.VersionChange.Backups
	back := reopen(t, b, "15")
	vc := compute(t, back, mid).VersionChange
	want := []string{
		"stop-app-services", "switch-back:frappe", "switch-back:erpnext", "python-env", "node:frappe",
		"node:erpnext", "remove-flow-server", "await-restore",
	}
	if vc == nil || !vc.Back || vc.From != "16" || vc.To != "15" || !slices.Equal(stepIDs(vc.Steps), want) {
		t.Fatalf("weg.toml back on 15 plans %+v, want going back %q", vc, want)
	}
	goBack(t, back, mid)
	waiting := loadState(t, b.Dir)
	// A change forward after this must move the code again; only the
	// stop, which recorded the apps, and the backups stay done.
	if done := waiting.VersionChange.Done; !slices.Equal(done, []string{
		"stop-app-services", "backup:one.localhost", "backup:two.localhost", "await-restore",
	}) {
		t.Errorf("going back left done %q", done)
	}
	g := &isolatedGit{Runner: run.Exec{}}
	_, err := Compute(context.Background(), g, reopen(t, b, "16"), waiting)
	if !isRefusal(err, errs.CodeChangeUnfinished) {
		t.Errorf("sync on 16 while sites await restore = %v, want a %s refusal", err, errs.CodeChangeUnfinished)
	}
	restoreSites(t, back, backups)
	var progress bytes.Buffer
	if err = ApplyVersionChange(context.Background(), newVCRunner(b), back, loadState(t, b.Dir),
		vcOpts(t, &progress)); err != nil {
		t.Fatalf("finishing: %v\n%s", err, progress.String())
	}
	if got := headings(progress.String()); !slices.Equal(got, []string{"build", "start"}) {
		t.Errorf("finishing ran %q, want build and start", got)
	}
	final := loadState(t, b.Dir)
	if final.VersionChange != nil || final.Frappe != "15" {
		t.Fatalf("after going back: frappe %q, version change %+v", final.Frappe, final.VersionChange)
	}
	if again := compute(t, back, final); !again.Empty() {
		t.Errorf("a sync after going back plans %q, version change %+v", kinds(again), again.VersionChange)
	}
}

func TestAnInterruptedGoingBackRunsItsCodeStepsAgain(t *testing.T) {
	b, st, _ := completedChange(t)
	v := newVCRunner(b)
	v.hook = func(l string) error {
		if l == "[devbox] exec $B/apps/erpnext: yarn install" {
			return &run.ExitError{Name: "yarn", Code: 1}
		}
		return nil
	}
	if err := ApplyVersionChange(context.Background(), v, b, st, vcOpts(t, &bytes.Buffer{})); err == nil {
		t.Fatal("going back succeeded with yarn install failing")
	}
	mid := loadState(t, b.Dir)
	if mid.Frappe != "16" || !mid.VersionChange.Completed || mid.VersionChange.Done != nil {
		t.Fatalf("an interrupted going back recorded frappe %q, done %q", mid.Frappe, mid.VersionChange.Done)
	}
	// The rerun switches the code back again rather than trusting an
	// earlier run's progress.
	goBack(t, b, mid)
	after := loadState(t, b.Dir).VersionChange
	if !slices.Equal(after.Done, []string{string(KindAwaitRestore)}) {
		t.Errorf("going back recorded done %q, want only await-restore", after.Done)
	}
}

func TestGoingBackAwaitingRestoreRefusesTheNewVersion(t *testing.T) {
	b, st, _ := completedChange(t)
	goBack(t, b, st)
	mid := loadState(t, b.Dir)
	g := &isolatedGit{Runner: run.Exec{}}
	_, err := Compute(context.Background(), g, reopen(t, b, "16"), mid)
	if !isRefusal(err, errs.CodeChangeUnfinished) {
		t.Fatalf("sync with weg.toml on 16 while sites await restore = %v, want a %s refusal",
			err, errs.CodeChangeUnfinished)
	}
	for _, want := range []string{"back to 15", RestoreCommand("one.localhost"), RestoreCommand("two.localhost")} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q:\n%s", want, err)
		}
	}
	if len(g.calls) != 0 {
		t.Errorf("a refused plan ran %q", g.calls)
	}
}
