package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/compose"
	"github.com/gavindsouza/weg/internal/files/procs"
	"github.com/gavindsouza/weg/internal/run"
)

// Generous bounds: the host running the tests is busy.
var testStop = StopOptions{WaitTimeout: 60 * time.Second, TermGrace: 3 * time.Second}

// shellSpec adds process name running script under sh to spec.
func shellSpec(spec compose.Config, name, script string) compose.Config {
	spec.Processes[name] = compose.Process{Command: shellCommand("sh", "-c", script)}
	return spec
}

// groupsOf returns every group rec names, launcher first.
func groupsOf(t *testing.T, rec *procs.Record) []procs.Group {
	t.Helper()
	groups := []procs.Group{rec.Launcher}
	for _, c := range rec.Children {
		if c.Pid == 0 {
			t.Fatalf("child %s has no recorded pid", c.Name)
		}
		groups = append(groups, procs.Group{Pid: c.Pid, Start: c.Start})
	}
	return groups
}

// assertGroupsGone checks that kill(-pgid, 0) finds no member of any group.
func assertGroupsGone(t *testing.T, groups []procs.Group) {
	t.Helper()
	for _, g := range groups {
		if err := unix.Kill(-g.Pid, 0); !errors.Is(err, unix.ESRCH) {
			t.Errorf("group %d: kill(-pgid, 0) = %v, want ESRCH", g.Pid, err)
		}
	}
}

// assertGroupsAlive checks that every group's leader still runs with the
// recorded start time.
func assertGroupsAlive(t *testing.T, groups []procs.Group) {
	t.Helper()
	for _, g := range groups {
		start, err := startTime(g.Pid)
		if err != nil || start != g.Start || !groupAlive(g.Pid) {
			t.Errorf("group %d: leader start %d (%v), want alive with start %d", g.Pid, start, err, g.Start)
		}
	}
}

// One process takes a second to exit after SIGTERM, which down sends after
// it has already answered. Stop still returns only once the launcher group
// and every child group are gone.
func TestStopReturnsOnlyAfterEveryRecordedGroupExited(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(shortDir(t), "bench")
	b := realBench(t, dir)
	spec := shellSpec(sleepSpec("a"), "slow", `trap "sleep 1; exit 0" TERM; while :; do sleep 0.2; done`)
	st, err := Start(t.Context(), run.Exec{}, b, spec, StartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	groups := groupsOf(t, loadRecord(t, dir))
	res, err := Stop(t.Context(), run.Exec{}, b, testStop)
	if err != nil {
		t.Fatal(err)
	}
	assertGroupsGone(t, groups)
	if res.Outcome != Stopped || res.Forced {
		t.Errorf("Stop = %+v, want stopped by down", res)
	}
	if _, statErr := os.Lstat(st.Socket); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("socket %s after Stop: %v, want gone", st.Socket, statErr)
	}
	if _, found, _ := procs.Load(dir); found {
		t.Error("the record outlived a complete Stop")
	}
	again, err := Stop(t.Context(), run.Exec{}, b, testStop)
	if err != nil || again.Outcome != NotRunning {
		t.Errorf("second Stop = %+v, %v; want not running", again, err)
	}
}

// With bench A's daemon killed and its socket file removed, Stop signals
// A's recorded groups, killing one that ignores SIGTERM, and leaves bench
// B's processes untouched.
func TestStopWithSocketGoneLeavesNoProcessAndSparesSecondBench(t *testing.T) {
	t.Parallel()
	dirA := filepath.Join(shortDir(t), "a")
	dirB := filepath.Join(shortDir(t), "b")
	a, b := realBench(t, dirA), realBench(t, dirB)
	specA := shellSpec(sleepSpec("a", "b"), "stubborn", `trap "" TERM; while :; do sleep 0.2; done`)
	if _, err := Start(t.Context(), run.Exec{}, a, specA, StartOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := Start(t.Context(), run.Exec{}, b, sleepSpec("a", "b"), StartOptions{}); err != nil {
		t.Fatal(err)
	}
	recA, recB := loadRecord(t, dirA), loadRecord(t, dirB)
	groupsA, groupsB := groupsOf(t, recA), groupsOf(t, recB)

	// The launcher is the process-compose this test's own Start created.
	killLauncher(t, recA.Launcher)
	if err := os.Remove(recA.Socket); err != nil {
		t.Fatal(err)
	}
	res, err := Stop(t.Context(), run.Exec{}, a, testStop)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != Stopped || !res.Forced {
		t.Errorf("Stop(A) = %+v, want stopped by signals", res)
	}
	assertGroupsGone(t, groupsA)
	if _, found, _ := procs.Load(dirA); found {
		t.Error("A's record outlived a complete Stop")
	}
	assertGroupsAlive(t, groupsB)

	resB, err := Stop(t.Context(), run.Exec{}, b, testStop)
	if err != nil || resB.Outcome != Stopped || resB.Forced {
		t.Errorf("Stop(B) = %+v, %v; want stopped by down", resB, err)
	}
	assertGroupsGone(t, groupsB)
}

// killLauncher sends SIGKILL to the launcher a Start of this test recorded,
// after checking it is still that process, and waits until it is gone.
func killLauncher(t *testing.T, g procs.Group) {
	t.Helper()
	if procStart(t, g.Pid) != g.Start {
		t.Fatalf("launcher %d no longer has its recorded start time", g.Pid)
	}
	if err := syscall.Kill(g.Pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if start, err := startTime(g.Pid); err != nil || start != g.Start {
			return
		}
	}
	t.Fatalf("launcher %d outlived SIGKILL", g.Pid)
}

// writeRecord records group g as the launcher of the bench at dir, made in
// this boot, with a socket nothing serves.
func writeRecord(t *testing.T, dir string, g procs.Group) {
	t.Helper()
	boot, err := bootID()
	if err != nil {
		t.Fatal(err)
	}
	err = procs.Update(dir, func(rec *procs.Record) error {
		*rec = procs.Record{Socket: filepath.Join(dir, "gone.sock"), BootID: boot, Launcher: g}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// assertRefused checks that Stop failed with exit 1, naming each pid, and
// kept the record.
func assertRefused(t *testing.T, dir string, err error, pids ...int) {
	t.Helper()
	if err == nil || errs.ExitCode(err) != errs.ExitFailure {
		t.Fatalf("Stop = %v, want a failure with exit 1", err)
	}
	for _, pid := range pids {
		if !strings.Contains(err.Error(), strconv.Itoa(pid)) {
			t.Errorf("Stop's error does not name pid %d:\n%v", pid, err)
		}
	}
	if _, found, _ := procs.Load(dir); !found {
		t.Error("Stop removed the record of a group it did not stop")
	}
}

// A recorded group whose number now belongs to an unrelated process, told
// by its start time, is reported and never signalled.
func TestReusedGroupNumberIsNotSignalled(t *testing.T) {
	t.Parallel()
	p := startGroup(t, "sleep 300")
	start := procStart(t, p.Pid())
	dir := t.TempDir()
	writeRecord(t, dir, procs.Group{Pid: p.Pid(), Start: start + 1})
	_, err := Stop(t.Context(), run.Exec{}, Bench{Dir: dir}, testStop)
	assertRefused(t, dir, err, p.Pid())
	assertGroupsAlive(t, []procs.Group{{Pid: p.Pid(), Start: start}})
}

// A group whose leader is gone and whose remaining member started before
// the recorded start time is reported and never signalled.
func TestLeaderGoneGroupWithOlderMemberIsAmbiguous(t *testing.T) {
	t.Parallel()
	p := startGroup(t, "sleep 300 & exit 0")
	pgid := p.Pid()
	if err := p.Wait(); err != nil {
		t.Fatal(err)
	}
	members := waitMembers(t, pgid, 1)
	bench := t.TempDir()
	writeRecord(t, bench, procs.Group{Pid: pgid, Start: members[0].Start + 1})
	_, err := Stop(t.Context(), run.Exec{}, Bench{Dir: bench}, testStop)
	assertRefused(t, bench, err, members[0].Pid)
	if got := waitMembers(t, pgid, 1); got[0] != members[0] {
		t.Errorf("member %+v replaced by %+v", members[0], got[0])
	}
}

// ptyChildEnv marks the copy of the test binary that runs on the pty, and
// ptyBenchEnv names its bench.
const (
	ptyChildEnv = "WEG_SERVICES_PTY_CHILD"
	ptyBenchEnv = "WEG_SERVICES_PTY_BENCH"
)

// A copy of the test binary leads a session on a new pty and starts a
// bench. Closing the pty hangs that session up, which ends the copy with
// SIGHUP; every group the bench recorded keeps running until Stop.
func TestStartSurvivesItsTerminalClosing(t *testing.T) {
	if os.Getenv(ptyChildEnv) == "1" {
		terminalChild(t)
		return
	}
	t.Parallel()
	dir := filepath.Join(shortDir(t), "bench")
	b := realBench(t, dir)
	master, slave := openPty(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	t.Cleanup(cancel)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child, err := run.Exec{}.Start(ctx, run.Cmd{
		Name:    self,
		Args:    []string{"-test.run=^TestStartSurvivesItsTerminalClosing$"},
		Env:     append(os.Environ(), ptyChildEnv+"=1", ptyBenchEnv+"="+dir),
		Stdin:   slave,
		Stdout:  slave,
		Stderr:  slave,
		Session: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = slave.Close(); err != nil {
		t.Fatal(err)
	}
	// Read without a second goroutine: a blocked read would keep the
	// master open past Close. The read ends with "ready" or, when the
	// child exits early, with EIO.
	if out, ok := readUntil(master, "ready"); !ok {
		_ = child.Wait()
		t.Fatalf("the child never got ready:\n%s", out)
	}
	if err = master.Close(); err != nil {
		t.Fatal(err)
	}
	var exit *run.ExitError
	if err = child.Wait(); !errors.As(err, &exit) || exit.Signal != syscall.SIGHUP {
		t.Fatalf("child ended with %v, want SIGHUP from the closed terminal", err)
	}
	rec := loadRecord(t, dir)
	groups := groupsOf(t, rec)
	assertGroupsAlive(t, groups)
	assertStates(t, b, map[string]string{"a": StateRunning, "b": StateRunning})

	res, err := Stop(t.Context(), run.Exec{}, b, testStop)
	if err != nil || res.Outcome != Stopped {
		t.Fatalf("Stop = %+v, %v", res, err)
	}
	assertGroupsGone(t, groups)
}

// hangupWait bounds how long the copy on the pty waits for the hangup's
// SIGHUP once a read has seen the terminal close.
const hangupWait = time.Minute

// terminalChild runs in the copy of the test binary on the pty: it starts
// the bench, says so, and waits on the terminal until the hangup ends it.
// Closing the master wakes a blocked read with EIO before the kernel sends
// the session SIGHUP, so a read that fails that way waits for the signal
// rather than ending the copy first.
func terminalChild(t *testing.T) {
	t.Helper()
	out := os.NewFile(1, "tty-out")
	b := Bench{Dir: os.Getenv(ptyBenchEnv)}
	if _, err := Start(t.Context(), run.Exec{}, b, sleepSpec("a", "b"), StartOptions{}); err != nil {
		_, _ = fmt.Fprintln(out, "start failed:", err)
		t.Fatal(err)
	}
	if _, err := fmt.Fprintln(out, "ready"); err != nil {
		t.Fatal(err)
	}
	tty := os.NewFile(0, "tty")
	buf := make([]byte, 64)
	for {
		_, err := tty.Read(buf)
		if errors.Is(err, syscall.EIO) {
			time.Sleep(hangupWait)
		}
		if err != nil {
			t.Fatalf("the terminal closed without a hangup: %v", err)
		}
	}
}

// readUntil reads f until what it read contains want or a read fails.
func readUntil(f *os.File, want string) (string, bool) {
	var got []byte
	buf := make([]byte, 256)
	for !strings.Contains(string(got), want) {
		n, err := f.Read(buf)
		got = append(got, buf[:n]...)
		if err != nil {
			return string(got), strings.Contains(string(got), want)
		}
	}
	return string(got), true
}

// openPty opens a new pty pair and returns its master and slave. It skips
// the test only when /dev/ptmx cannot be opened.
func openPty(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	mfd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skipf("open /dev/ptmx: %v", err)
	}
	master := os.NewFile(uintptr(mfd), "ptmx")
	t.Cleanup(func() { _ = master.Close() })
	if err = unix.IoctlSetPointerInt(mfd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatalf("unlock pty: %v", err)
	}
	n, err := unix.IoctlGetInt(mfd, unix.TIOCGPTN)
	if err != nil {
		t.Fatalf("pty number: %v", err)
	}
	name := "/dev/pts/" + strconv.Itoa(n)
	sfd, err := unix.Open(name, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("open %s: %v", name, err)
	}
	slave := os.NewFile(uintptr(sfd), name)
	t.Cleanup(func() { _ = slave.Close() })
	return master, slave
}

// After process-compose is killed, its children run on as orphans and the
// record is the only handle on them. A second Start must not launch over
// them and replace that record: it refuses, names them and keeps the
// record, so Stop still stops every one of them.
func TestStartRefusesWhileAKilledDaemonsGroupsRun(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(shortDir(t), "a")
	b := realBench(t, dir)
	if _, err := Start(t.Context(), run.Exec{}, b, sleepSpec("a", "b"), StartOptions{}); err != nil {
		t.Fatal(err)
	}
	rec := loadRecord(t, dir)
	killLauncher(t, rec.Launcher)
	children := groupsOf(t, rec)[1:]

	_, err := Start(t.Context(), run.Exec{}, b, sleepSpec("a", "b"), StartOptions{})
	if err == nil || errs.ExitCode(err) != errs.ExitFailure {
		t.Fatalf("Start over orphans = %v, want a failure with exit 1", err)
	}
	for _, c := range rec.Children {
		if !strings.Contains(err.Error(), strconv.Itoa(c.Pid)) {
			t.Errorf("Start's error does not name %s (%d):\n%v", c.Name, c.Pid, err)
		}
	}
	if again := loadRecord(t, dir); again.Launcher != rec.Launcher || !slices.Equal(again.Children, rec.Children) {
		t.Errorf("record = %+v, want it kept as %+v", again, rec)
	}
	assertGroupsAlive(t, children)

	res, err := Stop(t.Context(), run.Exec{}, b, testStop)
	if err != nil || res.Outcome != Stopped || !res.Forced {
		t.Fatalf("Stop = %+v, %v; want stopped by signals", res, err)
	}
	assertGroupsGone(t, children)
}

// A launcher recorded by another start, alive and passing the guard but
// not yet answering, keeps a second Start from launching.
func TestStartRefusesWhileARecordedLauncherRuns(t *testing.T) {
	t.Parallel()
	p := startGroup(t, "sleep 300")
	dir := filepath.Join(shortDir(t), "b")
	writeRecord(t, dir, procs.Group{Pid: p.Pid(), Start: procStart(t, p.Pid())})
	f := fakeRunner("^")
	_, err := Start(t.Context(), f, Bench{Dir: dir}, sleepSpec("a"), StartOptions{})
	if err == nil || !strings.Contains(err.Error(), strconv.Itoa(p.Pid())) {
		t.Fatalf("Start = %v, want a refusal naming launcher %d", err, p.Pid())
	}
	for _, c := range f.Calls() {
		if slices.Contains(c.Args, "up") {
			t.Errorf("Start launched %q over a live launcher", c.Args)
		}
	}
	if rec := loadRecord(t, dir); rec.Launcher.Pid != p.Pid() {
		t.Errorf("launcher record = %+v, want %d kept", rec.Launcher, p.Pid())
	}
}

// A recorded launcher whose number now belongs to another process fails
// the guard, so it is not this bench's and Start replaces the record.
func TestStartReplacesARecordOfAReusedGroup(t *testing.T) {
	t.Parallel()
	p := startGroup(t, "sleep 300")
	dir := filepath.Join(shortDir(t), "c")
	writeRecord(t, dir, procs.Group{Pid: p.Pid(), Start: procStart(t, p.Pid()) + 1})
	f := fakeRunner("^")
	if _, err := Start(t.Context(), f, Bench{Dir: dir}, sleepSpec("a", "b"), StartOptions{}); err != nil {
		t.Fatal(err)
	}
	if rec := loadRecord(t, dir); rec.Launcher.Pid == p.Pid() {
		t.Errorf("record still names the reused group %d", p.Pid())
	}
}
