package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"syscall"
	"time"
)

// waitDelay bounds how long Wait waits after the context is cancelled for
// the group to exit and release its output pipes.
const waitDelay = 5 * time.Second

// Exec is the Runner that starts real processes.
type Exec struct{}

var _ Runner = Exec{}

// Run starts c and waits for it to exit.
func (Exec) Run(ctx context.Context, c Cmd) error {
	return run(ctx, c, nil)
}

// Output runs c and returns its standard output.
func (Exec) Output(ctx context.Context, c Cmd) ([]byte, error) {
	var stdout bytes.Buffer
	c.Stdout = &stdout
	var stderr *bytes.Buffer
	if c.Stderr == nil {
		stderr = &bytes.Buffer{}
		c.Stderr = stderr
	}
	err := run(ctx, c, stderr)
	return stdout.Bytes(), err
}

// Start starts c in its own process group and returns without waiting.
func (Exec) Start(ctx context.Context, c Cmd) (Process, error) {
	if err := validate(c); err != nil {
		return nil, err
	}
	cmd, release := command(ctx, c)
	if err := cmd.Start(); err != nil {
		return nil, withRelease(fmt.Errorf("start %s: %w", c.Name, err), release)
	}
	return &process{ctx: ctx, name: c.Name, cmd: cmd, release: release}, nil
}

// Stream starts c in its own process group with a pipe on its standard
// input. The pipe comes from exec.Cmd.StdinPipe, whose writes fail with
// EPIPE once the process is gone; an io.Pipe in Cmd.Stdin would leave the
// next write blocked forever instead.
func (Exec) Stream(ctx context.Context, c Cmd) (Stream, error) {
	if c.Stdin != nil {
		return nil, fmt.Errorf("stream to %s: Cmd.Stdin must be nil", c.Name)
	}
	if c.Foreground {
		return nil, fmt.Errorf("stream to %s: Cmd.Foreground must be false", c.Name)
	}
	if err := validate(c); err != nil {
		return nil, err
	}
	var stderr *bytes.Buffer
	if c.Stderr == nil {
		stderr = &bytes.Buffer{}
		c.Stderr = stderr
	}
	cmd, _ := command(ctx, c)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("open standard input of %s: %w", c.Name, err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", c.Name, err)
	}
	return &stream{ctx: ctx, name: c.Name, cmd: cmd, in: in, stderr: stderr}, nil
}

// validate refuses a Cmd whose fields contradict each other.
func validate(c Cmd) error {
	if c.Session && c.Foreground {
		return fmt.Errorf("start %s: Cmd.Session and Cmd.Foreground exclude each other", c.Name)
	}
	return nil
}

func run(ctx context.Context, c Cmd, stderr *bytes.Buffer) error {
	if err := validate(c); err != nil {
		return err
	}
	cmd, release := command(ctx, c)
	if err := cmd.Start(); err != nil {
		return withRelease(fmt.Errorf("start %s: %w", c.Name, err), release)
	}
	err := cmd.Wait()
	if ctx.Err() != nil {
		// Wait returns once the leader exits; the rest of the group, such
		// as the program a wrapper started, may still be shutting down
		// and holding its locks.
		if gerr := awaitGroupGone(cmd.Process.Pid); gerr != nil {
			err = errors.Join(err, gerr)
		}
	}
	var captured []byte
	if stderr != nil {
		captured = stderr.Bytes()
	}
	return withRelease(waitError(ctx, c.Name, err, captured), release)
}

// command builds the exec.Cmd for c. The returned release gives the
// terminal back to weg's group once the child has exited or failed to
// start; it is safe to call more than once.
func command(ctx context.Context, c Cmd) (*exec.Cmd, func() error) {
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = c.Env
	cmd.Stdin = c.Stdin
	cmd.Stdout = c.Stdout
	cmd.Stderr = c.Stderr
	cmd.ExtraFiles = c.ExtraFiles
	cmd.WaitDelay = waitDelay
	release := ownGroup(cmd, c)
	return cmd, release
}

// withRelease calls release and adds its failure to err. A child's own
// failure stays reachable through errors.As.
func withRelease(err error, release func() error) error {
	relErr := release()
	if relErr == nil {
		return err
	}
	return errors.Join(err, relErr)
}

// waitError maps the result of exec.Cmd.Wait. A cancelled context wins over
// the exit status it caused, so callers see context.Canceled.
func waitError(ctx context.Context, name string, err error, stderr []byte) error {
	if err == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("%s: %w: %w", name, ctxErr, err)
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		exit := &ExitError{Name: name, Code: ee.ExitCode(), Stderr: stderr, err: ee}
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			exit.Signal = ws.Signal()
		}
		return exit
	}
	return fmt.Errorf("wait for %s: %w", name, err)
}

type process struct {
	ctx     context.Context
	name    string
	cmd     *exec.Cmd
	release func() error
}

func (p *process) Pid() int { return p.cmd.Process.Pid }

func (p *process) Wait() error {
	return withRelease(waitError(p.ctx, p.name, p.cmd.Wait(), nil), p.release)
}

// Signal sends sig to the group the process leads. The group id is the
// leader's pid, because the leader was started with Setpgid or Setsid.
func (p *process) Signal(sig syscall.Signal) error {
	return signalGroup(p.cmd.Process.Pid, sig)
}

type stream struct {
	ctx    context.Context
	name   string
	cmd    *exec.Cmd
	in     io.WriteCloser
	stderr *bytes.Buffer
}

// Write writes p to the process's standard input. Go ignores SIGPIPE on
// descriptors other than standard output and error, so a process that has
// exited makes Write return EPIPE rather than stop weg.
func (s *stream) Write(p []byte) (int, error) {
	n, err := s.in.Write(p)
	if err != nil {
		return n, fmt.Errorf("write to %s: %w", s.name, err)
	}
	return n, nil
}

// Close closes standard input, waits for the process and returns what Run
// would. The process's own failure wins over a failure to close the pipe.
func (s *stream) Close() error {
	closeErr := s.in.Close()
	waitErr := s.cmd.Wait()
	var captured []byte
	if s.stderr != nil {
		captured = s.stderr.Bytes()
	}
	if err := waitError(s.ctx, s.name, waitErr, captured); err != nil {
		return err
	}
	if closeErr != nil {
		return fmt.Errorf("close standard input of %s: %w", s.name, closeErr)
	}
	return nil
}
