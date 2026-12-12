//go:build unix

package run

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// ownGroup starts cmd as the leader of a new process group, or of a new
// session when c.Session is set, and makes context cancellation send
// SIGTERM to that whole group. When c.Foreground applies, the new group
// also becomes the terminal's foreground group, and the returned function
// gives the terminal back to weg's group; otherwise it does nothing.
func ownGroup(cmd *exec.Cmd, c Cmd) func() error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := signalGroup(cmd.Process.Pid, syscall.SIGTERM)
		if errors.Is(err, ErrGroupGone) {
			return os.ErrProcessDone
		}
		return err
	}
	if c.Session {
		// A session leader leads a group of the same number, so the group
		// signalling above still holds. Ctty counts in the child's
		// descriptors here: 0 is its standard input.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: isTerminal(c.Stdin), Ctty: 0}
		return func() error { return nil }
	}
	fd, ok := foregroundTerminal(c)
	if !ok {
		return func() error { return nil }
	}
	// With Foreground set, Ctty is a descriptor number in weg, not in the
	// child, and the child takes the terminal before its signal mask is
	// restored, so the kernel does not stop it with SIGTTOU.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Foreground: true, Ctty: fd}
	return sync.OnceValue(func() error { return reclaimTerminal(fd) })
}

// foregroundTerminal returns the descriptor of c.Stdin when c asks for the
// terminal and weg's group is the foreground group of the terminal on
// c.Stdin. TIOCGPGRP fails on anything other than weg's controlling
// terminal, so a pipe, a file or another terminal never qualifies.
func foregroundTerminal(c Cmd) (int, bool) {
	if !c.Foreground {
		return 0, false
	}
	f, ok := c.Stdin.(*os.File)
	if !ok || f == nil {
		return 0, false
	}
	fd := int(f.Fd())
	pgrp, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP)
	if err != nil || pgrp != syscall.Getpgrp() {
		return 0, false
	}
	return fd, true
}

// isTerminal reports whether r is an open file on a terminal.
func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok || f == nil {
		return false
	}
	_, err := unix.IoctlGetTermios(int(f.Fd()), termiosRequest)
	return err == nil
}

// reclaimTerminal makes weg's group the foreground group of the terminal on
// fd again. Weg is in the background while it does so, and a background
// process that sets the foreground group gets SIGTTOU, which would stop weg
// unless ignored.
func reclaimTerminal(fd int) error {
	signal.Ignore(syscall.SIGTTOU)
	defer signal.Reset(syscall.SIGTTOU)
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPGRP, syscall.Getpgrp()); err != nil {
		return fmt.Errorf("give the terminal back to weg: %w", err)
	}
	return nil
}

// signalGroup sends sig to process group pgid after kill(-pgid, 0) shows
// the group still has members.
func signalGroup(pgid int, sig syscall.Signal) error {
	// kill(-1) would reach every process weg may signal, and kill(0) weg's
	// own group; neither is a group this package started.
	if pgid <= 1 {
		return fmt.Errorf("signal process group %d: not a group run started", pgid)
	}
	if err := syscall.Kill(-pgid, 0); err != nil {
		return groupError(pgid, err)
	}
	if err := syscall.Kill(-pgid, sig); err != nil {
		return groupError(pgid, err)
	}
	return nil
}

func groupError(pgid int, err error) error {
	if errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("signal process group %d: %w", pgid, ErrGroupGone)
	}
	return fmt.Errorf("signal process group %d: %w", pgid, err)
}
