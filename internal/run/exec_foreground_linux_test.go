package run

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// ptyChildEnv marks the copy of the test binary that runs on the pty.
const ptyChildEnv = "WEG_RUN_PTY_CHILD"

// TestForegroundTerminal runs a copy of the test binary as a session leader
// on a new pty, so the pty is its controlling terminal and its group is the
// foreground group. That copy runs a shell with Foreground set which reads
// a line from the terminal; a shell left in the background would be stopped
// by SIGTTIN instead. It then reports whether the terminal came back.
func TestForegroundTerminal(t *testing.T) {
	if os.Getenv(ptyChildEnv) == "1" {
		foregroundChild(t)
		return
	}
	t.Parallel()
	master, slave := openPty(t)

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestForegroundTerminal$")
	cmd.Env = append(os.Environ(), ptyChildEnv+"=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := slave.Close(); err != nil {
		t.Fatal(err)
	}
	read := make(chan string, 1)
	go func() {
		// Reading the master fails with EIO once every copy of the slave is
		// closed; what came before is the whole transcript.
		out, _ := io.ReadAll(master)
		read <- string(out)
	}()
	if _, err := io.WriteString(master, "hi\n"); err != nil {
		t.Fatal(err)
	}
	waitErr := cmd.Wait()
	out := <-read
	if waitErr != nil {
		t.Fatalf("child: %v\n%s", waitErr, out)
	}
	if !strings.Contains(out, "got-hi") || !strings.Contains(out, "restored") {
		t.Errorf("pty transcript lacks got-hi or restored:\n%s", out)
	}
}

// foregroundChild runs in the copy of the test binary on the pty.
func foregroundChild(t *testing.T) {
	t.Helper()
	tty := os.NewFile(0, "tty")
	out := os.NewFile(1, "tty-out")
	c := sh("read l; echo got-$l")
	c.Stdin, c.Stdout, c.Stderr = tty, out, out
	c.Foreground = true
	if err := (Exec{}).Run(t.Context(), c); err != nil {
		t.Fatalf("Run: %v", err)
	}
	pgrp, err := unix.IoctlGetInt(0, unix.TIOCGPGRP)
	if err != nil {
		t.Fatalf("TIOCGPGRP: %v", err)
	}
	if pgrp != syscall.Getpgrp() {
		t.Fatalf("terminal foreground group %d, want weg's %d", pgrp, syscall.Getpgrp())
	}
	if _, err := fmt.Fprintln(out, "restored"); err != nil {
		t.Fatal(err)
	}
}

// openPty opens a new pty pair and returns its master and slave. It skips
// the test only when /dev/ptmx cannot be opened.
func openPty(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	mfd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skipf("open /dev/ptmx: %v", err)
	}
	master := os.NewFile(uintptr(mfd), "ptmx")
	t.Cleanup(func() { _ = master.Close() })
	if err = unix.IoctlSetPointerInt(mfd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatalf("unlock pty: %v", err)
	}
	n, err := unix.IoctlGetInt(mfd, unix.TIOCGPTN)
	if err != nil {
		t.Fatalf("pty number: %v", err)
	}
	name := "/dev/pts/" + strconv.Itoa(n)
	sfd, err := unix.Open(name, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("open %s: %v", name, err)
	}
	slave := os.NewFile(uintptr(sfd), name)
	t.Cleanup(func() { _ = slave.Close() })
	return master, slave
}
