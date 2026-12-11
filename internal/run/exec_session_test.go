package run

import (
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// A Session child leads a new session and a process group of the same
// number, so the group signalling every Cmd relies on still reaches it.
func TestSessionLeadsNewSession(t *testing.T) {
	t.Parallel()
	c := sh("sleep 30")
	c.Session = true
	p, err := Exec{}.Start(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	pid := p.Pid()
	sid, sidErr := unix.Getsid(pid)
	pgid, pgidErr := unix.Getpgid(pid)
	own, ownErr := unix.Getsid(0)
	if err := p.Signal(syscall.SIGTERM); err != nil {
		t.Errorf("Signal: %v", err)
	}
	if err := p.Wait(); err == nil {
		t.Error("Wait after SIGTERM returned nil, want the signal")
	}
	if sidErr != nil || pgidErr != nil || ownErr != nil {
		t.Fatalf("getsid/getpgid: %v, %v, %v", sidErr, pgidErr, ownErr)
	}
	if sid != pid || pgid != pid {
		t.Errorf("child %d has session %d and group %d, want both %d", pid, sid, pgid, pid)
	}
	if own == sid {
		t.Errorf("child shares the test's session %d", own)
	}
}

func TestSessionRefusesForeground(t *testing.T) {
	t.Parallel()
	c := sh("true")
	c.Session, c.Foreground = true, true
	const want = "exclude each other"
	if err := (Exec{}).Run(t.Context(), c); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Run = %v, want an error containing %q", err, want)
	}
	if p, err := (Exec{}).Start(t.Context(), c); err == nil || p != nil {
		t.Errorf("Start = %v, %v; want an error", p, err)
	}
	if s, err := (Exec{}).Stream(t.Context(), Cmd{Name: "cat", Session: true, Foreground: true}); err == nil || s != nil {
		t.Errorf("Stream = %v, %v; want an error", s, err)
	}
	if _, err := (Exec{}).Stream(t.Context(), Cmd{Name: "true", Session: true}); err != nil {
		t.Errorf("Stream with Session alone = %v, want nil", err)
	}
}
