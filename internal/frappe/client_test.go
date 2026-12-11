package frappe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
)

func TestReplyOnFD3WhileHelperPrints(t *testing.T) {
	f := newHelperFixture(t, "")
	rep, err := f.client.exchange(context.Background(), "eval", evalArgs{Code: "print('hello')"})
	if err != nil {
		t.Fatalf("eval: %v (stderr %q)", err, f.stderr)
	}
	if rep.Channel != "fd3" || !rep.OK {
		t.Errorf("reply channel %q ok %v, want fd3 and ok", rep.Channel, rep.OK)
	}
	if got := f.stdout.String(); got != "hello\n" {
		t.Errorf("stdout = %q, want exactly %q", got, "hello\n")
	}
	if got := f.stubEvents(t); got != "init connect set_user commit destroy" {
		t.Errorf("frappe calls = %q", got)
	}

	f.stdout.Reset()
	if err := f.client.Eval(context.Background(), "print('hello')", ""); err != nil {
		t.Fatalf("Eval: %v", err)
	}
	if got := f.stdout.String(); got != "hello\n" {
		t.Errorf("Eval stdout = %q, want exactly %q", got, "hello\n")
	}
}

func TestReplyFileWhenWrapperClosesFD3(t *testing.T) {
	f := newHelperFixture(t, "")
	f.client.Bench.Wrapper = []string{"sh", "-c", `exec 3>&-; exec "$@"`, "sh"}
	assertFileChannel(t, f)
}

func TestReplyFileWhenFD3IsNotThePipe(t *testing.T) {
	f := newHelperFixture(t, "")
	f.client.Bench.Wrapper = []string{"sh", "-c", `exec 3>/dev/null; exec "$@"`, "sh"}
	assertFileChannel(t, f)
}

func assertFileChannel(t *testing.T, f *helperFixture) {
	t.Helper()
	probe, err := f.client.Probe(context.Background())
	if err != nil {
		t.Fatalf("probe: %v (stderr %q)", err, f.stderr)
	}
	if probe.Channel != "file" || probe.Python == "" {
		t.Errorf("probe = %+v, want channel file and an interpreter version", probe)
	}
	if err := f.client.Eval(context.Background(), "print('still data')", ""); err != nil {
		t.Fatalf("eval through the reply file: %v", err)
	}
	if got := f.stdout.String(); got != "still data\n" {
		t.Errorf("stdout = %q", got)
	}
}

func TestProbeOnFD3(t *testing.T) {
	f := newHelperFixture(t, "")
	probe, err := f.client.Probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if probe.Channel != "fd3" {
		t.Errorf("channel = %q, want fd3", probe.Channel)
	}
}

func TestNoReplyIsAFailureAndNeverRetried(t *testing.T) {
	dir := t.TempDir()
	counter := filepath.Join(dir, "runs")
	f := newHelperFixture(t, "echo run >> '"+counter+"'\necho boom >&2\nexit 7\n")
	err := f.client.Eval(context.Background(), "print('never')", "")
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeHelperNoReply {
		t.Fatalf("error = %v, want code %s", err, errs.CodeHelperNoReply)
	}
	if errs.ExitCode(err) != errs.ExitFailure {
		t.Errorf("exit code = %d, want %d", errs.ExitCode(err), errs.ExitFailure)
	}
	if !strings.Contains(e.Message, "boom") {
		t.Errorf("message %q does not quote stderr", e.Message)
	}
	data, readErr := os.ReadFile(counter)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if runs := strings.Count(string(data), "run\n"); runs != 1 {
		t.Errorf("the helper ran %d times, want 1", runs)
	}
}

func TestGrandchildHoldingThePipe(t *testing.T) {
	saved := replyGrace
	replyGrace = 200 * time.Millisecond
	t.Cleanup(func() { replyGrace = saved })
	for _, tt := range []struct {
		name, closeFD3, channel string
	}{
		{"reply on fd 3", "", "fd3"},
		{"reply in the file", " 3>&-", "file"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "sleep.pid")
			// The grandchild keeps descriptor 3 open but not stdout or
			// stderr, so only the reply pipe is held.
			f := newHelperFixture(t, "sleep 30 </dev/null >/dev/null 2>&1 &\n"+
				"echo $! > '"+pidFile+"'\n"+
				"exec '"+hostInterpreter(t)+"' \"$@\""+tt.closeFD3+"\n")
			t.Cleanup(func() { stopSleeper(t, pidFile) })
			start := time.Now()
			rep, err := f.client.exchange(context.Background(), "probe", nil)
			if err != nil {
				t.Fatalf("probe: %v (stderr %q)", err, f.stderr)
			}
			if elapsed := time.Since(start); elapsed > 10*time.Second {
				t.Errorf("the call took %v; the grandchild held weg", elapsed)
			}
			if rep.Channel != tt.channel {
				t.Errorf("channel = %q, want %q", rep.Channel, tt.channel)
			}
		})
	}
}

// stopSleeper ends the sleep a grandchild test started.
func stopSleeper(t *testing.T, pidFile string) {
	t.Helper()
	data, err := os.ReadFile(pidFile)
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 1 {
		return
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
}

func TestLargeUserOutput(t *testing.T) {
	f := newHelperFixture(t, "")
	const size = 1 << 20
	const code = "import sys\nsys.stdout.write('x' * 1048576)\nsys.stderr.write('e' * 70000)\n"
	if err := f.client.Eval(context.Background(), code, ""); err != nil {
		t.Fatal(err)
	}
	if f.stdout.Len() != size {
		t.Errorf("stdout has %d bytes, want %d", f.stdout.Len(), size)
	}
	if f.stderr.Len() != 70000 {
		t.Errorf("stderr has %d bytes, want 70000", f.stderr.Len())
	}
}

func TestExceptionKeepsTypeMessageAndTraceback(t *testing.T) {
	f := newHelperFixture(t, "")
	err := f.client.Eval(context.Background(), "raise ValueError('bad value')", "<snippet>")
	var exc *Exception
	if !errors.As(err, &exc) {
		t.Fatalf("error = %v, want an *Exception", err)
	}
	if exc.Type != "ValueError" || exc.Message != "bad value" {
		t.Errorf("exception = %q %q", exc.Type, exc.Message)
	}
	// An exception now comes back as the cause of a coded error.
	if err.Error() != "Frappe ValueError: bad value" || errs.ExitCode(err) != errs.ExitFailure {
		t.Errorf("Error() = %q, exit %d", err.Error(), errs.ExitCode(err))
	}
	if tb := Traceback(err); !strings.Contains(tb, "<snippet>") || !strings.Contains(tb, "ValueError") {
		t.Errorf("traceback = %q", tb)
	}
	if Traceback(errors.New("plain")) != "" {
		t.Error("a plain error has no traceback")
	}
	if got := f.stubEvents(t); got != "init connect set_user rollback destroy" {
		t.Errorf("frappe calls = %q", got)
	}
}

func TestCancelledCallIsInterrupted(t *testing.T) {
	f := newHelperFixture(t, "")
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	start := time.Now()
	err := f.client.Eval(ctx, "import time\ntime.sleep(30)", "")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if errs.ExitCode(err) != errs.ExitInterrupted {
		t.Errorf("exit code = %d, want %d", errs.ExitCode(err), errs.ExitInterrupted)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("cancel took %v", elapsed)
	}
}

func TestInheritedLaunchVariablesDoNotSwitchMode(t *testing.T) {
	f := newHelperFixture(t, "")
	t.Setenv(execArgvEnv, `{"cwd": "/", "argv": ["false"]}`)
	t.Setenv(frappeArgvEnv, `["/"]`)
	probe, err := f.client.Probe(context.Background())
	if err != nil {
		t.Fatalf("probe: %v (stderr %q)", err, f.stderr)
	}
	if probe.Channel != "fd3" {
		t.Errorf("channel = %q", probe.Channel)
	}
}

// The helper names its bench to Frappe, whatever the caller's environment
// says. Without it a frappe linked by path derives another bench.
func TestHelperGetsTheBenchRoot(t *testing.T) {
	f := newHelperFixture(t, "")
	t.Setenv("FRAPPE_BENCH_ROOT", "/elsewhere")
	code := "import os; print(os.environ['FRAPPE_BENCH_ROOT'])"
	if err := f.client.Eval(context.Background(), code, ""); err != nil {
		t.Fatalf("Eval: %v (stderr %q)", err, f.stderr)
	}
	if got, want := f.stdout.String(), f.client.Bench.Dir+"\n"; got != want {
		t.Errorf("FRAPPE_BENCH_ROOT = %q, want %q", got, want)
	}
}

func TestReplyFileIsRemoved(t *testing.T) {
	f := newHelperFixture(t, "")
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	if _, err := f.client.Probe(context.Background()); err != nil {
		t.Fatal(err)
	}
	left, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("left behind %v", left)
	}
}

func TestTailBufferKeepsTheEnd(t *testing.T) {
	tail := &tailBuffer{limit: 4}
	for _, s := range []string{"ab", "cdef", "g"} {
		if _, err := tail.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if tail.String() != "defg" {
		t.Errorf("tail = %q, want %q", tail.String(), "defg")
	}
}
