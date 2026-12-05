//go:build unix

package run

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// ownGroup starts cmd as the leader of a new process group and makes
// context cancellation send SIGTERM to that whole group.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := signalGroup(cmd.Process.Pid, syscall.SIGTERM)
		if errors.Is(err, ErrGroupGone) {
			return os.ErrProcessDone
		}
		return err
	}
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
