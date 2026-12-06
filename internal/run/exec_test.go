package run

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func sh(script string) Cmd {
	return Cmd{Name: "sh", Args: []string{"-c", script}}
}

func TestRunExitCode(t *testing.T) {
	t.Parallel()
	err := Exec{}.Run(t.Context(), sh("exit 3"))
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("err = %v, want *ExitError", err)
	}
	if ee.Code != 3 || ee.Name != "sh" {
		t.Errorf("name/code = %s/%d, want sh/3", ee.Name, ee.Code)
	}
	if ee.Error() != "sh: exit status 3" {
		t.Errorf("Error() = %q", ee.Error())
	}
	var raw *exec.ExitError
	if !errors.As(err, &raw) {
		t.Errorf("Unwrap does not reach *exec.ExitError")
	}
}

func TestOutput(t *testing.T) {
	t.Parallel()
	out, err := Exec{}.Output(t.Context(), sh("echo hello"))
	if err != nil || string(out) != "hello\n" {
		t.Fatalf("Output = %q, %v; want \"hello\\n\", nil", out, err)
	}

	out, err = Exec{}.Output(t.Context(), sh("echo partial; echo broken >&2; exit 2"))
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("err = %v, want *ExitError", err)
	}
	if ee.Code != 2 || string(ee.Stderr) != "broken\n" || string(out) != "partial\n" {
		t.Errorf("code/stderr/out = %d/%q/%q", ee.Code, ee.Stderr, out)
	}
}

func TestOutputLeavesGivenStderr(t *testing.T) {
	t.Parallel()
	var stderr strings.Builder
	c := sh("echo broken >&2; exit 1")
	c.Stderr = &stderr
	_, err := Exec{}.Output(t.Context(), c)
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("err = %v, want *ExitError", err)
	}
	if stderr.String() != "broken\n" || ee.Stderr != nil {
		t.Errorf("given stderr = %q, captured = %q", stderr.String(), ee.Stderr)
	}
}

func TestDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	c := sh("pwd -P")
	c.Dir = dir
	out, err := Exec{}.Output(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != want {
		t.Errorf("pwd = %q, want %q", got, want)
	}
}

// Not parallel: t.Setenv changes the environment of the test process.
func TestEnv(t *testing.T) {
	t.Setenv("WEG_RUN_INHERIT", "inherited")
	script := `echo "${WEG_RUN_INHERIT-unset} ${WEG_RUN_SET-unset}"`

	out, err := Exec{}.Output(t.Context(), sh(script))
	if err != nil || string(out) != "inherited unset\n" {
		t.Errorf("nil Env: %q, %v", out, err)
	}

	c := sh(script)
	c.Env = []string{"WEG_RUN_SET=replaced"}
	out, err = Exec{}.Output(t.Context(), c)
	if err != nil || string(out) != "unset replaced\n" {
		t.Errorf("set Env: %q, %v", out, err)
	}
}

func TestStdin(t *testing.T) {
	t.Parallel()
	c := Cmd{Name: "cat", Stdin: strings.NewReader("piped")}
	out, err := Exec{}.Output(t.Context(), c)
	if err != nil || string(out) != "piped" {
		t.Errorf("Output = %q, %v", out, err)
	}
}

func TestStartFailure(t *testing.T) {
	t.Parallel()
	c := Cmd{Name: filepath.Join(t.TempDir(), "missing")}
	if err := (Exec{}).Run(t.Context(), c); err == nil {
		t.Error("Run of a missing binary succeeded")
	}
	if _, err := (Exec{}).Start(t.Context(), c); err == nil {
		t.Error("Start of a missing binary succeeded")
	}
}

func TestLookPath(t *testing.T) {
	t.Parallel()
	if path, err := LookPath("sh"); err != nil || !filepath.IsAbs(path) {
		t.Errorf("LookPath(sh) = %q, %v", path, err)
	}
	if _, err := LookPath("weg-run-no-such-binary"); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("LookPath of a missing binary: %v, want exec.ErrNotFound", err)
	}
}

// startWithChild starts a shell that backgrounds sleep 30 and waits for it,
// and returns the shell's process and the pid of the sleep.
func startWithChild(ctx context.Context, t *testing.T) (Process, int) {
	t.Helper()
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	c := sh("sleep 30 & echo $!; wait")
	c.Stdout = pw
	p, err := Exec{}.Start(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sigErr := p.Signal(syscall.SIGKILL); sigErr != nil && !errors.Is(sigErr, ErrGroupGone) {
			t.Errorf("cleanup: %v", sigErr)
		}
	})
	line, err := bufio.NewReader(pr).ReadString('\n')
	if err != nil {
		t.Fatalf("read child pid: %v", err)
	}
	child, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("child pid %q: %v", line, err)
	}
	go func() { _, _ = io.Copy(io.Discard, pr) }()
	return p, child
}

// waitGone polls until pid no longer exists, for up to 5s. It only probes
// with signal 0.
func waitGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("process %d still exists after 5s (kill 0: %v)", pid, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSignalReachesGroup(t *testing.T) {
	t.Parallel()
	p, child := startWithChild(t.Context(), t)
	if err := p.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	var ee *ExitError
	if err := p.Wait(); !errors.As(err, &ee) || ee.Code != -1 {
		t.Errorf("Wait = %v, want a signal *ExitError", err)
	}
	waitGone(t, child)
}

func TestCancelStopsGroup(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	p, child := startWithChild(ctx, t)
	cancel()
	if err := p.Wait(); !errors.Is(err, context.Canceled) {
		t.Errorf("Wait = %v, want context.Canceled", err)
	}
	waitGone(t, child)
}

func TestSignalAfterWait(t *testing.T) {
	t.Parallel()
	p, err := Exec{}.Start(t.Context(), sh("exit 0"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Pid() <= 1 {
		t.Fatalf("Pid = %d", p.Pid())
	}
	if err := p.Wait(); err != nil {
		t.Fatal(err)
	}
	if err := p.Signal(syscall.SIGTERM); !errors.Is(err, ErrGroupGone) {
		t.Errorf("Signal after Wait = %v, want ErrGroupGone", err)
	}
}

func TestSignalRefusesSpecialGroups(t *testing.T) {
	t.Parallel()
	for _, pgid := range []int{-1, 0, 1} {
		if err := signalGroup(pgid, 0); err == nil {
			t.Errorf("signalGroup(%d) succeeded", pgid)
		}
	}
}

func TestCancelDuringRun(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	timer := time.AfterFunc(100*time.Millisecond, cancel)
	t.Cleanup(func() { timer.Stop() })
	begin := time.Now()
	err := Exec{}.Run(ctx, Cmd{Name: "sleep", Args: []string{"30"}})
	if elapsed := time.Since(begin); elapsed >= waitDelay {
		t.Errorf("Run returned after %s, want under %s", elapsed, waitDelay)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Run = %v, want context.Canceled", err)
	}
}

func TestStreamEchoes(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	c := Cmd{Name: "cat", Stdout: &out}
	s, err := Exec{}.Stream(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	for _, chunk := range []string{"blob\n", "commit refs/heads/x\n"} {
		if _, err := io.WriteString(s, chunk); err != nil {
			t.Fatalf("Write: %v", err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if out.String() != "blob\ncommit refs/heads/x\n" {
		t.Errorf("stdout = %q", out.String())
	}
}

func TestStreamExitError(t *testing.T) {
	t.Parallel()
	s, err := Exec{}.Stream(t.Context(), sh("echo boom >&2; exit 3"))
	if err != nil {
		t.Fatal(err)
	}
	var ee *ExitError
	if err := s.Close(); !errors.As(err, &ee) {
		t.Fatalf("Close = %v, want *ExitError", err)
	}
	if ee.Code != 3 || string(ee.Stderr) != "boom\n" {
		t.Errorf("code/stderr = %d/%q, want 3/\"boom\\n\"", ee.Code, ee.Stderr)
	}
}

// A process that exits without reading makes Write fail with EPIPE; it must
// not block, and it must not stop the test process with SIGPIPE.
func TestStreamWriteToExitedProcess(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	s, err := Exec{}.Stream(ctx, Cmd{Name: "true"})
	if err != nil {
		t.Fatal(err)
	}
	begin := time.Now()
	_, err = s.Write(make([]byte, 1<<20))
	if !errors.Is(err, syscall.EPIPE) || !strings.HasPrefix(err.Error(), "write to true: ") {
		t.Errorf("Write = %v, want \"write to true: \" wrapping EPIPE", err)
	}
	if ctx.Err() != nil {
		t.Errorf("Write returned only after the 10s guard, %s", time.Since(begin))
	}
	if err := s.Close(); err != nil {
		t.Errorf("Close = %v, want nil for an exit status of 0", err)
	}
}

func TestStreamCancel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	s, err := Exec{}.Stream(ctx, Cmd{Name: "sleep", Args: []string{"30"}})
	if err != nil {
		t.Fatal(err)
	}
	timer := time.AfterFunc(100*time.Millisecond, cancel)
	t.Cleanup(func() { timer.Stop() })
	begin := time.Now()
	<-ctx.Done()
	err = s.Close()
	if elapsed := time.Since(begin); elapsed >= waitDelay {
		t.Errorf("Close returned after %s, want under %s", elapsed, waitDelay)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Close = %v, want context.Canceled", err)
	}
}

func TestStreamRefusesStdin(t *testing.T) {
	t.Parallel()
	c := Cmd{Name: "cat", Stdin: strings.NewReader("given")}
	if s, err := (Exec{}).Stream(t.Context(), c); err == nil || s != nil {
		t.Errorf("Stream with Stdin set = %v, %v; want an error", s, err)
	}
	if _, err := (Exec{}).Stream(t.Context(), Cmd{Name: filepath.Join(t.TempDir(), "missing")}); err == nil {
		t.Error("Stream of a missing binary succeeded")
	}
}
