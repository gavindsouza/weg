package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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
	cmd := command(ctx, c)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", c.Name, err)
	}
	return &process{ctx: ctx, name: c.Name, cmd: cmd}, nil
}

func run(ctx context.Context, c Cmd, stderr *bytes.Buffer) error {
	cmd := command(ctx, c)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", c.Name, err)
	}
	err := cmd.Wait()
	var captured []byte
	if stderr != nil {
		captured = stderr.Bytes()
	}
	return waitError(ctx, c.Name, err, captured)
}

func command(ctx context.Context, c Cmd) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = c.Env
	cmd.Stdin = c.Stdin
	cmd.Stdout = c.Stdout
	cmd.Stderr = c.Stderr
	cmd.WaitDelay = waitDelay
	ownGroup(cmd)
	return cmd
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
		return &ExitError{Name: name, Code: ee.ExitCode(), Stderr: stderr, err: ee}
	}
	return fmt.Errorf("wait for %s: %w", name, err)
}

type process struct {
	ctx  context.Context
	name string
	cmd  *exec.Cmd
}

func (p *process) Pid() int { return p.cmd.Process.Pid }

func (p *process) Wait() error {
	return waitError(p.ctx, p.name, p.cmd.Wait(), nil)
}

// Signal sends sig to the group the process leads. The group id is the
// leader's pid, because the leader was started with Setpgid.
func (p *process) Signal(sig syscall.Signal) error {
	return signalGroup(p.cmd.Process.Pid, sig)
}
