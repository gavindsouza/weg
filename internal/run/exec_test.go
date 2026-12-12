package run

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	if ee.Code != 3 || ee.Name != "sh" || ee.Signal != 0 {
		t.Errorf("name/code/signal = %s/%d/%v, want sh/3/0", ee.Name, ee.Code, ee.Signal)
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

// A cancelled Run returns only once the whole group has exited, not just
// its leader: here the leader dies at once on SIGTERM while a member it
// started takes a moment to finish, as a program behind a wrapper does.
func TestCancelWaitsForTheWholeGroup(t *testing.T) {
	t.Parallel()
	done := filepath.Join(t.TempDir(), "done")
	ready := filepath.Join(t.TempDir(), "ready")
	member := `trap 'sleep 0.5; touch "$1"; exit 0' TERM; touch "$2"; while :; do sleep 0.05; done`
	c := sh(`sh -c '` + strings.ReplaceAll(member, `'`, `'\''`) + `' member "$0" "$1" & exec sleep 30`)
	c.Args = append(c.Args, done, ready)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		for {
			if _, err := os.Stat(ready); err == nil {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	err := Exec{}.Run(ctx, c)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Run = %v, want context.Canceled", err)
	}
	if _, serr := os.Stat(done); serr != nil {
		t.Errorf("Run returned before the group's other member finished: %v", serr)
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

func TestStreamRefusesForeground(t *testing.T) {
	t.Parallel()
	c := Cmd{Name: "cat", Foreground: true}
	if s, err := (Exec{}).Stream(t.Context(), c); err == nil || s != nil {
		t.Errorf("Stream with Foreground set = %v, %v; want an error", s, err)
	}
}

// pipe returns both ends of an os.Pipe, closed when the test ends.
func pipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})
	return r, w
}

func TestExtraFilesRun(t *testing.T) {
	t.Parallel()
	r, w := pipe(t)
	c := sh("printf reply >&3")
	c.ExtraFiles = []*os.File{w}
	if err := (Exec{}).Run(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(r)
	if err != nil || string(got) != "reply" {
		t.Errorf("fd 3 = %q, %v; want \"reply\"", got, err)
	}
}

// The child holds the only other copy of the writing end, so once the
// parent closes its own, reading to EOF ends exactly when the child exits.
func TestExtraFilesStart(t *testing.T) {
	t.Parallel()
	r, w := pipe(t)
	c := sh("printf reply >&3")
	c.ExtraFiles = []*os.File{w}
	p, err := Exec{}.Start(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(r)
	if err != nil || string(got) != "reply" {
		t.Errorf("fd 3 = %q, %v; want \"reply\"", got, err)
	}
	if err := p.Wait(); err != nil {
		t.Errorf("Wait = %v", err)
	}
}

// Foreground without a terminal on standard input changes nothing: input
// still arrives and the child still leads its own process group.
func TestForegroundWithoutTerminal(t *testing.T) {
	t.Parallel()
	r, w := pipe(t)
	if _, err := io.WriteString(w, "from-pipe\n"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	for name, stdin := range map[string]io.Reader{
		"bytes.Reader": bytes.NewReader([]byte("from-pipe\n")),
		"pipe":         r,
	} {
		c := sh(`read l; echo "$l"; echo $$; cat /proc/$$/stat 2>/dev/null || echo none`)
		c.Stdin = stdin
		c.Foreground = true
		out, err := Exec{}.Output(t.Context(), c)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		lines := strings.SplitN(string(out), "\n", 3)
		if len(lines) < 3 || lines[0] != "from-pipe" {
			t.Fatalf("%s: output %q", name, out)
		}
		if runtime.GOOS != "linux" {
			continue
		}
		if pgrp := statField(t, lines[2], 5); pgrp != lines[1] {
			t.Errorf("%s: child %s is in group %s, want its own", name, lines[1], pgrp)
		}
	}
}

// statField returns field n, counted from 1, of a /proc/<pid>/stat line.
// The command name in field 2 may hold spaces, so fields after it are
// counted from its closing parenthesis.
func statField(t *testing.T, stat string, n int) string {
	t.Helper()
	end := strings.LastIndexByte(stat, ')')
	if end < 0 || n < 3 {
		t.Fatalf("stat %q: cannot read field %d", stat, n)
	}
	fields := strings.Fields(stat[end+1:])
	if len(fields) < n-2 {
		t.Fatalf("stat %q has no field %d", stat, n)
	}
	return fields[n-3]
}

func TestExitSignal(t *testing.T) {
	t.Parallel()
	err := Exec{}.Run(t.Context(), sh("kill -TERM $$"))
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("err = %v, want *ExitError", err)
	}
	if ee.Signal != syscall.SIGTERM || ee.Code != -1 {
		t.Errorf("signal/code = %v/%d, want %v/-1", ee.Signal, ee.Code, syscall.SIGTERM)
	}
}
