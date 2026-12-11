package services

import (
	"errors"
	"fmt"
	"io/fs"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/gavindsouza/weg/internal/files/procs"
)

// verdictKind is what the pid-reuse guard concluded about a recorded group.
type verdictKind int

const (
	// verdictOK: the group is the one weg recorded and may be signalled.
	verdictOK verdictKind = iota
	// verdictGone: the group has no members.
	verdictGone
	// verdictAmbiguous: the group has members that cannot be shown to be
	// the ones weg recorded, such as a reused group number.
	verdictAmbiguous
	// verdictUnsupported: this platform does not expose start times.
	verdictUnsupported
)

// verdict is the guard's conclusion, with the members found and why it was
// not ok.
type verdict struct {
	kind    verdictKind
	members []member
	reason  string
}

// inspector reads process identity. host reads the kernel's; tests pass
// their own.
type inspector struct {
	bootID       func() (string, error)
	startTime    func(pid int) (uint64, error)
	groupMembers func(pgid int) ([]member, error)
}

var host = inspector{bootID: bootID, startTime: startTime, groupMembers: groupMembers}

// verify checks recorded group rec, made in boot, against the processes
// running now. A live leader must have the recorded start time in the same
// boot. A group whose leader is gone qualifies only when every member
// started at or after the recorded start in the same boot. A group with no
// members is gone. kill(-pgid, 0) is never consulted: it cannot tell a
// reused number apart.
func verify(rec procs.Group, boot string) verdict { return host.verify(rec, boot) }

func (in inspector) verify(rec procs.Group, boot string) verdict {
	if rec.Pid <= 1 {
		return verdict{kind: verdictAmbiguous, reason: "not a group weg can signal"}
	}
	now, err := in.bootID()
	if err != nil {
		return unreadable(err)
	}
	start, err := in.startTime(rec.Pid)
	if err == nil {
		if mismatch := in.identity(rec, boot, now); mismatch != "" {
			return in.ambiguous(rec.Pid, mismatch)
		}
		if start != rec.Start {
			return in.ambiguous(rec.Pid, fmt.Sprintf(
				"its leader started at %d, the record says %d: the number was reused", start, rec.Start))
		}
		return verdict{kind: verdictOK}
	}
	if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ESRCH) {
		return unreadable(err)
	}
	members, err := in.groupMembers(rec.Pid)
	if err != nil {
		return unreadable(err)
	}
	if len(members) == 0 {
		return verdict{kind: verdictGone}
	}
	if mismatch := in.identity(rec, boot, now); mismatch != "" {
		return verdict{kind: verdictAmbiguous, members: members, reason: mismatch}
	}
	for _, m := range members {
		if m.Start < rec.Start {
			return verdict{kind: verdictAmbiguous, members: members, reason: fmt.Sprintf(
				"its leader is gone and process %d started at %d, before the recorded %d", m.Pid, m.Start, rec.Start)}
		}
	}
	return verdict{kind: verdictOK, members: members}
}

// identity returns why the record cannot be matched against boot now, or
// "" when it can. A record without a boot id or a start time was made
// where they could not be read and never matches.
func (inspector) identity(rec procs.Group, boot, now string) string {
	switch {
	case boot == "" || rec.Start == 0:
		return "the record has no start time to check"
	case boot != now:
		return "the record is from an earlier boot"
	}
	return ""
}

// ambiguous reports group pgid as not verified, with its current members.
func (in inspector) ambiguous(pgid int, reason string) verdict {
	members, err := in.groupMembers(pgid)
	if err != nil {
		reason += "; its members could not be read: " + err.Error()
	}
	return verdict{kind: verdictAmbiguous, members: members, reason: reason}
}

// unreadable turns a failure to read process identity into a verdict.
func unreadable(err error) verdict {
	if errors.Is(err, errUnsupported) {
		return verdict{kind: verdictUnsupported, reason: err.Error()}
	}
	return verdict{kind: verdictAmbiguous, reason: err.Error()}
}

// groupAlive reports whether process group pgid has members. It sends
// signal 0, which checks without delivering anything. A group of another
// user still counts as alive. It only tells whether to wait; it is never
// the basis of a signal.
func groupAlive(pgid int) bool {
	if pgid <= 1 {
		return false
	}
	err := unix.Kill(-pgid, 0)
	return err == nil || errors.Is(err, unix.EPERM)
}

// signalGroup sends sig to recorded group rec only when the guard, run
// again right before the signal, finds it ok. It returns the verdict that
// decided; an error means the signal was due but failed. A group that
// exits between the check and the signal counts as gone.
func signalGroup(rec procs.Group, boot string, sig syscall.Signal) (verdict, error) {
	if rec.Pid <= 1 {
		return verdict{kind: verdictAmbiguous, reason: "not a group weg can signal"}, nil
	}
	v := verify(rec, boot)
	if v.kind != verdictOK {
		return v, nil
	}
	if err := syscall.Kill(-rec.Pid, sig); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return verdict{kind: verdictGone}, nil
		}
		return v, fmt.Errorf("send %s to process group %d: %w", sig, rec.Pid, err)
	}
	return v, nil
}
