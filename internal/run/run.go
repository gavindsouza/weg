// Package run starts external processes. It is the only package that
// imports os/exec, and it always receives argv, never a shell string.
//
// Every process starts in its own process group, so cancelling its context
// or calling Process.Signal reaches the whole group rather than only the
// leader. A group is signalled only after kill(-pgid, 0) shows it still
// exists, and only the group this package started; processes are never
// selected by name.
//
// Because the group is new, a Ctrl-C typed at the terminal reaches weg and
// not the child, and the child cannot read the terminal. The one exception
// is a Cmd with Foreground set whose standard input is the terminal weg runs
// in the foreground of: its group takes the terminal until it exits, so an
// interactive child such as a console or a shell reads what is typed and
// receives Ctrl-C itself. Weg's group gets the terminal back on every path.
//
// A Cmd with Session set starts as the leader of a new session instead, for
// a daemon that must outlive weg: no hangup from weg's terminal and no
// Ctrl-C typed there reaches it. Its session id and process group id are
// both its pid.
//
// Stream starts a process with a pipe on its standard input, for a caller
// that feeds one long-lived process instead of starting one per item. That
// process gets its own process group like every other, so a Ctrl-C typed at
// the terminal reaches weg and not the child, and weg decides when to stop
// writing.
//
// Code that starts processes takes a Runner, so tests can pass a Fake.
package run

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
)

// ErrGroupGone reports that a process group has no members left to signal.
var ErrGroupGone = errors.New("process group gone")

// Cmd describes one process to start.
type Cmd struct {
	Name string
	Args []string
	Dir  string
	// Env nil inherits the environment of weg; non-nil replaces it.
	Env []string
	// Stdin nil reads from the null device.
	Stdin io.Reader
	// Stdout and Stderr nil discard the output.
	Stdout io.Writer
	Stderr io.Writer
	// ExtraFiles become descriptors 3, 4, ... in the child. The caller
	// owns them and closes its own copies; run closes none of them.
	ExtraFiles []*os.File
	// Foreground hands the terminal to the child's group while it runs,
	// when Stdin is a terminal whose foreground group is weg's own.
	// Otherwise it changes nothing. Stream refuses it.
	Foreground bool
	// Session starts the child as the leader of a new session, so it has
	// no controlling terminal and outlives the terminal weg runs in. When
	// Stdin is a terminal, that terminal becomes the child's controlling
	// terminal, which fails when it already belongs to another session.
	// Session with Foreground is an error.
	Session bool
}

// Runner starts processes.
type Runner interface {
	// Run starts c and waits for it to exit.
	Run(ctx context.Context, c Cmd) error
	// Output runs c and returns its standard output, ignoring c.Stdout.
	// When c.Stderr is nil, standard error is captured into the
	// *ExitError of a failed run.
	Output(ctx context.Context, c Cmd) ([]byte, error)
	// Start starts c and returns without waiting for it.
	Start(ctx context.Context, c Cmd) (Process, error)
	// Stream starts c with a pipe on its standard input and returns the
	// pipe's writing end. c.Stdin must be nil. Close closes the pipe, waits
	// for the process and returns what Run would. When c.Stderr is nil,
	// standard error is captured into the *ExitError of a failed run.
	Stream(ctx context.Context, c Cmd) (Stream, error)
}

// Stream is the writing end of a started process's standard input.
type Stream interface {
	io.Writer
	// Close closes standard input and waits for the process to exit.
	Close() error
}

// Process is a started process and the process group it leads.
type Process interface {
	Pid() int
	// Wait waits for the process to exit.
	Wait() error
	// Signal sends sig to the process group. It returns an error wrapping
	// ErrGroupGone when the group has no members left.
	Signal(sig syscall.Signal) error
}

// ExitError reports a process that exited with a non-zero status. Code is
// -1 when a signal ended it, and Signal then names that signal.
type ExitError struct {
	Name   string
	Code   int
	Signal syscall.Signal
	Stderr []byte

	err error
}

// Error names the command and how it ended.
func (e *ExitError) Error() string {
	if e.err != nil {
		return e.Name + ": " + e.err.Error()
	}
	return fmt.Sprintf("%s: exit status %d", e.Name, e.Code)
}

// Unwrap returns the underlying *exec.ExitError, if any.
func (e *ExitError) Unwrap() error { return e.err }

// LookPath finds name in PATH.
func LookPath(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("look up %s: %w", name, err)
	}
	return path, nil
}
