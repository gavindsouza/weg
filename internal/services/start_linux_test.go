package services

import (
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/gavindsouza/weg/internal/files/procs"
	"github.com/gavindsouza/weg/internal/run"
)

// realBench returns a bench directory for a real process-compose, with a
// cleanup that stops it: down over the socket, then SIGKILL to each group
// this bench recorded, or its daemon listed as running, that is still
// alive and whose leader still has the start time read for it. Nothing
// else is ever signalled. A running process the record does not hold
// fails the test.
func realBench(t *testing.T, dir string) Bench {
	t.Helper()
	if _, err := run.LookPath("process-compose"); err != nil {
		t.Fatalf("process-compose is not on PATH; run the tests inside nix develop: %v", err)
	}
	t.Cleanup(func() {
		if !stopRecorded(t, dir) {
			t.Error("recorded groups outlived down and had to be killed")
		}
	})
	return Bench{Dir: dir}
}

// stopRecorded reports whether down alone stopped every recorded group.
func stopRecorded(t *testing.T, dir string) bool {
	t.Helper()
	rec, found, err := procs.Load(dir)
	if err != nil || !found {
		return true
	}
	groups := []procs.Group{rec.Launcher}
	for _, c := range rec.Children {
		if c.Pid != 0 {
			groups = append(groups, procs.Group{Pid: c.Pid, Start: c.Start})
		}
	}
	ctx := context.Background()
	if answers(ctx, rec.Socket) {
		c := newClient(run.Exec{}, dir, dir, rec.Socket)
		groups = append(groups, unrecorded(t, rec, c)...)
		if err := c.down(ctx, defaultDownTimeout); err != nil {
			t.Logf("down: %v", err)
		}
	} else {
		for _, c := range rec.Children {
			if c.Pid == 0 {
				t.Errorf("child %s is recorded as pending and its daemon is gone: if it ran, nothing stops it", c.Name)
			}
		}
	}
	if waitGroupsGone(groups, 10*time.Second) {
		return true
	}
	for _, g := range groups {
		if start, err := startTime(g.Pid); err == nil && start == g.Start && groupAlive(g.Pid) {
			t.Logf("group %d outlived down; killing it", g.Pid)
			_ = unix.Kill(-g.Pid, unix.SIGKILL)
		}
	}
	return false
}

// unrecorded fails the test for each process the daemon lists as running
// that the record does not hold, and returns the group of each one with a
// pid, so the cleanup stops it too.
func unrecorded(t *testing.T, rec *procs.Record, c *client) []procs.Group {
	t.Helper()
	ps, err := c.list(context.Background())
	if err != nil {
		t.Logf("list: %v", err)
		return nil
	}
	var groups []procs.Group
	for _, p := range ps {
		if p.Status != StateRunning || slices.ContainsFunc(rec.Children, func(ch procs.Child) bool {
			return ch.Name == p.Name && ch.Pid == p.Pid && p.Pid != 0
		}) {
			continue
		}
		t.Errorf("process %s (pid %d) runs but the record does not hold its group", p.Name, p.Pid)
		if start, err := startTime(p.Pid); p.Pid > 1 && err == nil {
			groups = append(groups, procs.Group{Pid: p.Pid, Start: start})
		}
	}
	return groups
}

// waitGroupsGone waits until no recorded group has members.
func waitGroupsGone(groups []procs.Group, timeout time.Duration) bool {
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		alive := false
		for _, g := range groups {
			alive = alive || groupAlive(g.Pid)
		}
		if !alive {
			return true
		}
	}
	return false
}

// A bench too deep for an in-bench socket starts on the hashed fallback.
// The launcher leads its own session, each child leads its own group, and
// the record holds the kernel's start times. A second Start finds it
// running and starts nothing.
func TestStartRecordsGroups(t *testing.T) {
	t.Parallel()
	dir := deepBench(t)
	// Cleanups run last first: the socket directory must outlive the
	// cleanup that stops the bench over it.
	runtime := shortDir(t)
	b := realBench(t, dir)
	var progress bytes.Buffer
	opts := StartOptions{Getenv: envOf(map[string]string{"XDG_RUNTIME_DIR": runtime}), Progress: &progress}
	st, err := Start(t.Context(), run.Exec{}, b, sleepSpec("a", "b"), opts)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Running || st.AlreadyRunning || len(st.Socket) > socketPathMax || !strings.HasPrefix(st.Socket, runtime) {
		t.Errorf("Status = %+v; want running on a socket under %s within %d bytes", st, runtime, socketPathMax)
	}
	if !strings.Contains(progress.String(), st.Socket) {
		t.Errorf("progress %q does not name the socket", progress.String())
	}
	rec := loadRecord(t, dir)
	if boot, _ := bootID(); rec.BootID != boot || rec.Socket != st.Socket {
		t.Errorf("record boot id %q socket %q; want %q and %q", rec.BootID, rec.Socket, boot, st.Socket)
	}
	assertLauncher(t, rec.Launcher)
	assertChildren(t, rec, "a", "b")

	again, err := Start(t.Context(), run.Exec{}, b, sleepSpec("a", "b"), opts)
	if err != nil {
		t.Fatal(err)
	}
	if !again.AlreadyRunning || again.Socket != st.Socket {
		t.Errorf("second Start = %+v, want already running on %s", again, st.Socket)
	}
	if got := loadRecord(t, dir).Launcher; got != rec.Launcher {
		t.Errorf("second Start replaced the launcher %+v with %+v", rec.Launcher, got)
	}
	assertStates(t, b, map[string]string{"a": StateRunning, "b": StateRunning})
}

func loadRecord(t *testing.T, dir string) *procs.Record {
	t.Helper()
	rec, found, err := procs.Load(dir)
	if err != nil || !found {
		t.Fatalf("procs.Load = %v, %v", found, err)
	}
	return rec
}

// assertLauncher checks that the launcher leads its own session and group
// and that its start time is the kernel's.
func assertLauncher(t *testing.T, g procs.Group) {
	t.Helper()
	sid, sidErr := unix.Getsid(g.Pid)
	pgid, pgidErr := unix.Getpgid(g.Pid)
	if sidErr != nil || pgidErr != nil || sid != g.Pid || pgid != g.Pid {
		t.Errorf("launcher %d: session %d, group %d (%v, %v); want both its pid", g.Pid, sid, pgid, sidErr, pgidErr)
	}
	if want := procStart(t, g.Pid); g.Start != want {
		t.Errorf("launcher start = %d, want %d", g.Start, want)
	}
}

// assertChildren checks that each named child leads a group of its own,
// apart from the launcher's, with the kernel's start time.
func assertChildren(t *testing.T, rec *procs.Record, names ...string) {
	t.Helper()
	if len(rec.Children) != len(names) {
		t.Fatalf("children = %+v, want %v", rec.Children, names)
	}
	for i, c := range rec.Children {
		pgid, err := unix.Getpgid(c.Pid)
		if c.Name != names[i] || c.Pid == 0 || err != nil || pgid != c.Pid || c.Pid == rec.Launcher.Pid {
			t.Errorf("child %+v is in group %d (%v), want %s in a group of its own", c, pgid, err, names[i])
			continue
		}
		if want := procStart(t, c.Pid); c.Start != want {
			t.Errorf("child %s start = %d, want %d", c.Name, c.Start, want)
		}
	}
}

// assertStates checks the state of each named process as StatusOf reports.
func assertStates(t *testing.T, b Bench, want map[string]string) {
	t.Helper()
	st, err := StatusOf(t.Context(), run.Exec{}, b)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range st.Processes {
		got[p.Name] = p.Status
	}
	for name, state := range want {
		if got[name] != state {
			t.Errorf("%s is %q, want %q (all: %v)", name, got[name], state, got)
		}
	}
}

// Only starts the named process; the others stay disabled until started
// over the socket, and a process stopped over the socket leaves the rest
// running. Start with Only on a running daemon starts what is stopped.
func TestStartOnly(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(shortDir(t), "bench")
	b := realBench(t, dir)
	spec := sleepSpec("a", "b")
	ctx := t.Context()
	if _, err := Start(ctx, run.Exec{}, b, spec, StartOptions{Only: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	assertStates(t, b, map[string]string{"a": StateRunning, "b": StateDisabled})
	if err := StartProcesses(ctx, run.Exec{}, b, []string{"b"}); err != nil {
		t.Fatal(err)
	}
	assertStates(t, b, map[string]string{"a": StateRunning, "b": StateRunning})
	assertChildren(t, loadRecord(t, dir), "a", "b")
	if err := StopProcesses(ctx, run.Exec{}, b, []string{"b"}); err != nil {
		t.Fatal(err)
	}
	assertStates(t, b, map[string]string{"a": StateRunning, "b": StateCompleted})
	joined, err := Start(ctx, run.Exec{}, b, spec, StartOptions{Only: []string{"b"}})
	if err != nil {
		t.Fatal(err)
	}
	if joined.AlreadyRunning {
		t.Errorf("Start(Only b) with b stopped = %+v, want b started", joined)
	}
	assertStates(t, b, map[string]string{"b": StateRunning})
	again, err := Start(ctx, run.Exec{}, b, spec, StartOptions{Only: []string{"a"}})
	if err != nil || !again.AlreadyRunning {
		t.Errorf("Start(Only a) with a running = %+v, %v; want already running", again, err)
	}
}

// A plain start on a daemon that runs only some processes, as sync leaves
// it with MariaDB and Redis alone, starts the rest and records them.
func TestStartAllJoinsADaemonRunningSome(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(shortDir(t), "bench")
	b := realBench(t, dir)
	spec := sleepSpec("a", "b")
	ctx := t.Context()
	if _, err := Start(ctx, run.Exec{}, b, spec, StartOptions{Only: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	assertStates(t, b, map[string]string{"a": StateRunning, "b": StateDisabled})
	all, err := Start(ctx, run.Exec{}, b, spec, StartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if all.AlreadyRunning {
		t.Errorf("Start() with b disabled = %+v, want b started", all)
	}
	assertStates(t, b, map[string]string{"a": StateRunning, "b": StateRunning})
	assertChildren(t, loadRecord(t, dir), "a", "b")
}

// Once the daemon is down, the status comes from the record and the
// socket commands refuse.
func TestStatusFromRecord(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(shortDir(t), "bench")
	b := realBench(t, dir)
	st, err := Start(t.Context(), run.Exec{}, b, sleepSpec("a", "b"), StartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = Refresh(t.Context(), run.Exec{}, b); err != nil {
		t.Fatal(err)
	}
	rec := loadRecord(t, dir)
	if err = newClient(run.Exec{}, dir, dir, st.Socket).down(t.Context(), defaultDownTimeout); err != nil {
		t.Fatal(err)
	}
	groups := []procs.Group{rec.Launcher}
	for _, c := range rec.Children {
		groups = append(groups, procs.Group{Pid: c.Pid, Start: c.Start})
	}
	if !waitGroupsGone(groups, 10*time.Second) {
		t.Fatal("recorded groups outlived down")
	}
	after, err := StatusOf(t.Context(), run.Exec{}, b)
	if err != nil {
		t.Fatal(err)
	}
	if after.Running || len(after.Processes) != 2 || after.Processes[0].Status != StateStopped {
		t.Errorf("StatusOf after down = %+v, want stopped from the record", after)
	}
	if err = StopProcesses(t.Context(), run.Exec{}, b, []string{"a"}); err == nil {
		t.Error("StopProcesses without a daemon succeeded")
	}
}

func TestStatusWithoutRecord(t *testing.T) {
	t.Parallel()
	st, err := StatusOf(t.Context(), run.Exec{}, Bench{Dir: t.TempDir()})
	if err != nil || st.Running || len(st.Processes) != 0 {
		t.Errorf("StatusOf of a bench never started = %+v, %v", st, err)
	}
	if err := Refresh(t.Context(), run.Exec{}, Bench{Dir: t.TempDir()}); err == nil {
		t.Error("Refresh of a bench never started succeeded")
	}
}

// With no daemon answering, StatusOf reports the daemon as not running and
// a recorded child that still runs as Orphaned. The old code reported the
// bench as running.
func TestStatusOfOrphanedChild(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	child, err := run.Exec{}.Start(t.Context(), run.Cmd{Name: "sleep", Args: []string{"30"}, Session: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = child.Signal(unix.SIGKILL)
		_ = child.Wait()
	})
	start, err := startTime(child.Pid())
	if err != nil {
		t.Fatal(err)
	}
	boot, err := bootID()
	if err != nil {
		t.Fatal(err)
	}
	err = procs.Update(dir, func(rec *procs.Record) error {
		rec.Version = procs.Version
		rec.Socket = filepath.Join(dir, "none.sock")
		rec.BootID = boot
		rec.Launcher = procs.Group{Pid: 1 << 30}
		rec.Children = []procs.Child{
			{Name: "web", Pid: child.Pid(), Start: start},
			{Name: "gone", Pid: 1 << 30, Start: 1},
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	st, err := StatusOf(t.Context(), run.Exec{}, Bench{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	want := []Proc{
		{Name: "web", Status: StateOrphaned, Pid: child.Pid()},
		{Name: "gone", Status: StateStopped, Pid: 1 << 30},
	}
	if st.Running || !slices.Equal(st.Processes, want) {
		t.Errorf("StatusOf = %+v; want not running with %+v", st, want)
	}
}
