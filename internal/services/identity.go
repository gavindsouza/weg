package services

import (
	"errors"

	"golang.org/x/sys/unix"
)

// member is one process of a process group, by pid and kernel start time.
type member struct {
	Pid   int
	Start uint64
}

// groupAlive reports whether process group pgid has members. It sends
// signal 0, which checks without delivering anything. A group of another
// user still counts as alive.
func groupAlive(pgid int) bool {
	if pgid <= 1 {
		return false
	}
	err := unix.Kill(-pgid, 0)
	return err == nil || errors.Is(err, unix.EPERM)
}
