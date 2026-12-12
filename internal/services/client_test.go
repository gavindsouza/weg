package services

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gavindsouza/weg/internal/files/compose"
	"github.com/gavindsouza/weg/internal/files/procs"
	"github.com/gavindsouza/weg/internal/run"
)

// The pids lie above every pid_max, so no real process carries them.
const fakeList = `[{"name":"a","status":"Running","pid":1073741900},` +
	`{"name":"b","status":"Completed","pid":1073741901}]`

const fakeVersion = "Process Compose\nVersion:        v1.124.0\nCommit:         f471d83\n"

func sleepSpec(names ...string) compose.Config {
	c := compose.Config{Version: "0.5", Processes: map[string]compose.Process{}}
	for _, n := range names {
		c.Processes[n] = compose.Process{Command: shellCommand("sleep", "300")}
	}
	return c
}

// assertSocketFlags fails unless every process-compose argv the fake saw
// carries -U and -u <sock>.
func assertSocketFlags(t *testing.T, f *run.Fake, sock string) {
	t.Helper()
	seen := 0
	for _, c := range f.Calls() {
		argv := append([]string{c.Name}, c.Args...)
		i := slices.Index(argv, "process-compose")
		if i < 0 {
			continue
		}
		seen++
		rest := argv[i:]
		u := slices.Index(rest, "-u")
		if !slices.Contains(rest, "-U") || u < 0 || u+1 >= len(rest) || rest[u+1] != sock {
			t.Errorf("process-compose argv %q lacks -U -u %s", argv, sock)
		}
	}
	if seen == 0 {
		t.Error("process-compose was never run")
	}
}

func fakeRunner(prefix string) *run.Fake {
	f := &run.Fake{}
	f.Register(prefix+`process-compose version -U -u \S+$`, fakeVersion, 0)
	const up = `process-compose up -t=false -U -u \S+ -f \S+/\.weg/run/process-compose\.yaml --ordered-shutdown( \w+)*$`
	f.Register(prefix+up, "", 0)
	f.Register(prefix+`process-compose process list -o json -U -u \S+$`, fakeList, 0)
	return f
}

func TestStartWithFakeRunner(t *testing.T) {
	bench := filepath.Join(shortDir(t), "bench")
	f := fakeRunner("^")
	st, err := Start(t.Context(), f, Bench{Dir: bench}, sleepSpec("a", "b"), StartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f.Verify(t)
	sock := filepath.Join(bench, ".weg", "run", "pc.sock")
	assertSocketFlags(t, f, sock)
	if !st.Running || st.AlreadyRunning || st.Socket != sock || len(st.Processes) != 2 {
		t.Errorf("Status = %+v", st)
	}
	assertFakeLaunch(t, f.Calls()[1], bench)
	assertFakeRecord(t, bench, sock)
	if _, err := compose.Read(Paths(bench, bench).Compose); err != nil {
		t.Errorf("compose file: %v", err)
	}
}

// The record, the compose file and the launcher's log live under the
// project root; the launcher runs in the bench, where devbox.json is.
func TestStartRootApartFromBench(t *testing.T) {
	root := filepath.Join(shortDir(t), "p")
	bench := filepath.Join(root, ".weg", "bench")
	f := fakeRunner("^")
	if _, err := Start(t.Context(), f, Bench{Root: root, Dir: bench}, sleepSpec("a", "b"), StartOptions{}); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(root, ".weg", "run", "pc.sock")
	launch := f.Calls()[1]
	if launch.Dir != bench {
		t.Errorf("launcher directory = %q, want the bench %q", launch.Dir, bench)
	}
	if !slices.Contains(launch.Env, "PC_LOG_FILE="+filepath.Join(root, ".weg", "run", "process-compose.log")) {
		t.Errorf("launcher environment %q has no PC_LOG_FILE under the root", launch.Env)
	}
	assertFakeRecord(t, root, sock)
	if _, err := compose.Read(filepath.Join(root, ".weg", "run", "process-compose.yaml")); err != nil {
		t.Errorf("compose file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(bench, ".weg")); err == nil {
		t.Error("the bench got a .weg directory of its own")
	}
	h, err := Inspect(t.Context(), f, Bench{Root: root, Dir: bench})
	if err != nil || !h.Recorded || h.Socket != sock {
		t.Errorf("Inspect = %+v, %v; want the record under the root", h, err)
	}
}

// assertFakeLaunch checks that the launcher starts in a session of its
// own, reads nothing, writes to a file and logs inside the bench.
func assertFakeLaunch(t *testing.T, launch run.Cmd, bench string) {
	t.Helper()
	if !launch.Session || launch.Stdin != nil || launch.Stdout == nil || launch.Dir != bench {
		t.Errorf("launcher Cmd = %+v; want a session, no stdin, output to a file, the bench as directory", launch)
	}
	if !slices.ContainsFunc(launch.Env, func(e string) bool { return strings.HasPrefix(e, "PC_LOG_FILE="+bench) }) {
		t.Error("launcher has no PC_LOG_FILE in the bench")
	}
}

// assertFakeRecord checks the record a fake launch leaves: no start time
// for a pid no process has, and a completed child pending.
func assertFakeRecord(t *testing.T, bench, sock string) {
	t.Helper()
	rec, found, err := procs.Load(bench)
	if err != nil || !found {
		t.Fatalf("procs.Load = %v, %v", found, err)
	}
	if rec.Socket != sock || rec.Launcher.Pid == 0 || rec.Launcher.Start != 0 {
		t.Errorf("record %+v: want the socket, the fake launcher and no start time", rec)
	}
	want := []procs.Child{{Name: "a", Pid: 1073741900}, {Name: "b"}}
	if !slices.Equal(rec.Children, want) {
		t.Errorf("children = %+v, want %+v (a completed process is pending)", rec.Children, want)
	}
}

func TestStartThroughDevbox(t *testing.T) {
	bench := filepath.Join(shortDir(t), "bench")
	if err := os.MkdirAll(bench, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bench, "devbox.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := fakeRunner(`^devbox run -q -c ` + regexp.QuoteMeta(bench) + ` -- `)
	if _, err := Start(t.Context(), f, Bench{Dir: bench}, sleepSpec("a"), StartOptions{Only: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	f.Verify(t)
	assertSocketFlags(t, f, filepath.Join(bench, ".weg", "run", "pc.sock"))
	for _, c := range f.Calls() {
		if c.Name != "devbox" {
			t.Errorf("%s %q ran outside devbox", c.Name, c.Args)
		}
	}
	up := f.Calls()[1].Args
	if i := slices.Index(up, "--ordered-shutdown"); i < 0 || up[i+1] != "a" {
		t.Errorf("up argv %q does not name process a", up)
	}
}

func TestStartRefusesOldProcessCompose(t *testing.T) {
	bench := filepath.Join(shortDir(t), "bench")
	f := &run.Fake{}
	f.Register(`^process-compose version -U -u \S+$`, "Version:        v1.100.9\n", 0)
	_, err := Start(t.Context(), f, Bench{Dir: bench}, sleepSpec("a"), StartOptions{})
	if err == nil || !strings.Contains(err.Error(), "devbox.json") || !strings.Contains(err.Error(), "1.100.9") {
		t.Errorf("Start = %v, want a refusal naming the version and devbox.json", err)
	}
	f.Verify(t)
	if len(f.Calls()) != 1 {
		t.Errorf("calls after the refusal: %d, want only the version check", len(f.Calls()))
	}
}

func TestStartReportsEarlyExit(t *testing.T) {
	bench := filepath.Join(shortDir(t), "bench")
	if err := os.MkdirAll(Paths(bench, bench).Run, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Paths(bench, bench).Output, []byte("bind: address already in use\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &run.Fake{}
	f.Register(`^process-compose version `, fakeVersion, 0)
	f.Register(`^process-compose up `, "", 1)
	f.Register(`^process-compose process list `, "", 1)
	_, err := Start(t.Context(), f, Bench{Dir: bench}, sleepSpec("a"), StartOptions{})
	if err == nil || !strings.Contains(err.Error(), "address already in use") {
		t.Errorf("Start = %v, want the launcher's output", err)
	}
}

func TestVersionLess(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"1.124.0", "1.124.0", false},
		{"1.123.9", "1.124.0", true},
		{"1.125.0", "1.124.0", false},
		{"2.0", "1.124.0", false},
		{"1.124", "1.124.1", true},
		{"1.124.0-rc1", "1.124.0", false},
		{"dev", "1.124.0", true},
	}
	for _, tt := range tests {
		if got := versionLess(tt.a, tt.b); got != tt.want {
			t.Errorf("versionLess(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestVersionWithoutVersionLine(t *testing.T) {
	f := &run.Fake{}
	f.Register(`^process-compose version `, "nothing here\n", 0)
	c := newClient(f, "/b", "/b", "/b/s.sock")
	if _, err := c.version(t.Context()); err == nil {
		t.Error("version accepted output without a Version line")
	}
}

func TestReady(t *testing.T) {
	ps := []Proc{
		{Name: "a", Status: StateRunning, Pid: 1073741900},
		{Name: "b", Status: "Pending"},
		{Name: "c", Status: StateDisabled},
		{Name: "d", Status: StateRunning},
	}
	if ready(ps, nil) {
		t.Error("ready with b pending")
	}
	if !ready(ps, []string{"a", "c"}) {
		t.Error("not ready for a and c")
	}
	if ready(ps, []string{"d"}) {
		t.Error("ready with d running but no pid reported")
	}
	if ready(nil, nil) {
		t.Error("ready with no processes")
	}
	if got := describe(ps); got != "a Running, b Pending, c Disabled, d Running" {
		t.Errorf("describe = %q", got)
	}
}

// listSequence answers the process list with each of lists in turn,
// repeating the last, and every other call from its Fake. A process it
// starts runs until the test ends, as a launcher does.
type listSequence struct {
	*run.Fake
	mu    sync.Mutex
	lists []string
	seen  int
	done  chan struct{}
}

func newListSequence(t *testing.T, f *run.Fake, lists []string) *listSequence {
	t.Helper()
	s := &listSequence{Fake: f, lists: lists, done: make(chan struct{})}
	t.Cleanup(func() { close(s.done) })
	return s
}

func (s *listSequence) Start(ctx context.Context, c run.Cmd) (run.Process, error) {
	p, err := s.Fake.Start(ctx, c)
	if err != nil {
		return nil, err
	}
	return runningProcess{Process: p, done: s.done}, nil
}

// runningProcess is a fake process whose Wait returns once done closes.
type runningProcess struct {
	run.Process
	done <-chan struct{}
}

func (p runningProcess) Wait() error {
	<-p.done
	return p.Process.Wait()
}

func (s *listSequence) Output(ctx context.Context, c run.Cmd) ([]byte, error) {
	out, err := s.Fake.Output(ctx, c)
	if err != nil || !slices.Contains(c.Args, "list") {
		return out, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen++
	out = []byte(s.lists[0])
	if len(s.lists) > 1 {
		s.lists = s.lists[1:]
	}
	return out, nil
}

// process-compose can list a process as running before it reports its
// pid. These lists show that first, then the pid.
var pidLateLists = []string{
	`[{"name":"a","status":"Running","pid":0}]`,
	`[{"name":"a","status":"Running","pid":1073741900}]`,
}

// assertRecordedPid checks that child a is recorded with the pid the
// second list reports and that the list was asked for it.
func assertRecordedPid(t *testing.T, bench string, s *listSequence) {
	t.Helper()
	rec, found, err := procs.Load(bench)
	if err != nil || !found {
		t.Fatalf("procs.Load = %v, %v", found, err)
	}
	if want := []procs.Child{{Name: "a", Pid: 1073741900}}; !slices.Equal(rec.Children, want) {
		t.Errorf("children = %+v, want %+v: a running child recorded without its group", rec.Children, want)
	}
	if s.seen < 2 {
		t.Errorf("process list asked %d times, want it asked again for the pid", s.seen)
	}
}

// Start waits for the pid of a process listed as running, so the record
// never holds a running child stop cannot reach.
func TestStartWaitsForThePidOfARunningProcess(t *testing.T) {
	bench := filepath.Join(shortDir(t), "bench")
	s := newListSequence(t, fakeRunner("^"), pidLateLists)
	if _, err := Start(t.Context(), s, Bench{Dir: bench}, sleepSpec("a"), StartOptions{}); err != nil {
		t.Fatal(err)
	}
	assertRecordedPid(t, bench, s)
}

// Joining a running daemon waits for the pid of a process listed as
// running too, though it starts nothing.
func TestJoinWaitsForThePidOfARunningProcess(t *testing.T) {
	bench := filepath.Join(shortDir(t), "bench")
	sock := filepath.Join(shortDir(t), "pc.sock")
	if err := procs.Update(bench, func(rec *procs.Record) error { rec.Socket = sock; return nil }); err != nil {
		t.Fatal(err)
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	f := &run.Fake{}
	f.Register(`^process-compose process list -o json -U -u \S+$`, "", 0)
	s := newListSequence(t, f, pidLateLists)
	st, err := Start(t.Context(), s, Bench{Dir: bench}, sleepSpec("a"), StartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !st.AlreadyRunning {
		t.Errorf("Status = %+v, want already running", st)
	}
	assertRecordedPid(t, bench, s)
}

// The bench's process-compose.override.yaml is merged over the generated
// file, and with NoWatch a file that disables the watcher comes last.
func TestStartMergesTheOverrideAndDisablesTheWatcher(t *testing.T) {
	bench := filepath.Join(shortDir(t), "bench")
	if err := os.MkdirAll(bench, 0o755); err != nil {
		t.Fatal(err)
	}
	l := Paths(bench, bench)
	if err := os.WriteFile(l.Override, []byte("processes: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &run.Fake{}
	f.Register(`^process-compose version -U -u \S+$`, fakeVersion, 0)
	f.Register(`^process-compose up -t=false -U -u \S+ -f `+regexp.QuoteMeta(l.Compose)+
		` -f `+regexp.QuoteMeta(l.Override)+` -f `+regexp.QuoteMeta(l.NoWatch)+` --ordered-shutdown$`, "", 0)
	f.Register(`^process-compose process list -o json -U -u \S+$`, fakeList, 0)
	if _, err := Start(t.Context(), f, Bench{Dir: bench}, sleepSpec("a", "b"), StartOptions{NoWatch: true}); err != nil {
		t.Fatal(err)
	}
	f.Verify(t)
	data, err := os.ReadFile(l.NoWatch)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "processes:\n  watch:\n    disabled: true\n" {
		t.Errorf("no-watch file = %q", data)
	}
}

// Joining a running daemon with NoWatch starts every stopped process but
// the watcher.
func TestJoinWithNoWatchLeavesTheWatcherOff(t *testing.T) {
	bench := filepath.Join(shortDir(t), "bench")
	sock := filepath.Join(shortDir(t), "pc.sock")
	if err := procs.Update(bench, func(rec *procs.Record) error { rec.Socket = sock; return nil }); err != nil {
		t.Fatal(err)
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	f := &run.Fake{}
	// A completed process counts as settled once started again.
	f.Register(`^process-compose process list -o json -U -u \S+$`,
		`[{"name":"watch","status":"Disabled"},{"name":"web","status":"Completed"}]`, 0)
	f.Register(`^process-compose process start web -U -u \S+$`, "", 0)
	_, err = Start(t.Context(), f, Bench{Dir: bench}, sleepSpec("web", "watch"), StartOptions{NoWatch: true})
	if err != nil {
		t.Fatal(err)
	}
	f.Verify(t)
	for _, c := range f.Calls() {
		if slices.Contains(c.Args, "start") && slices.Contains(c.Args, "watch") {
			t.Errorf("Start asked to start the watcher: %q", c.Args)
		}
	}
}
