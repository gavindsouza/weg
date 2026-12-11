//go:build linux

package acceptance

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

// ctrlCWithin bounds the wait for weg to exit once Ctrl-C is typed.
const ctrlCWithin = 10 * time.Second

// Ctrl-C typed at a terminal ends a long-running command with exit 130.
// weg logs -f runs on a new pty as the leader of its own session, so the
// terminal's interrupt character reaches it the way it does in a shell.
// testscript.Main dispatches on the base name the binary runs as, so a
// symlink named weg runs weg.
func TestCtrlCExits130(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	weg := linkWeg(t, tmp)
	bench := filepath.Join(tmp, "bench")
	writeFiles(t, bench, map[string]string{
		"weg.toml":              "[frappe]\nversion = \"15\"\ndatabase = \"mariadb\"\n",
		".weg/run/logs/web.log": "seeded line\n",
	})
	master, slave := openPty(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	env := append(os.Environ(),
		"HOME="+tmp, "XDG_CONFIG_HOME="+filepath.Join(tmp, ".config"), "GORACE=atexit_sleep_ms=10")
	p, err := run.Exec{}.Start(ctx, run.Cmd{
		Name: weg, Args: []string{"logs", "-f", "web"}, Dir: bench, Env: env,
		Stdin: slave, Stdout: slave, Stderr: slave, Session: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = slave.Close(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- p.Wait() }()
	if out, ok := readUntil(master, "seeded line"); !ok {
		t.Fatalf("weg logs -f never printed the log:\n%s", out)
	}
	if _, err = master.Write([]byte{0x03}); err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-exited:
	case <-time.After(ctrlCWithin):
		t.Fatalf("weg logs -f was still running %s after Ctrl-C", ctrlCWithin)
	}
	var exit *run.ExitError
	if !errors.As(err, &exit) || exit.Code != errs.ExitInterrupted {
		t.Fatalf("weg logs -f ended with %v, want exit %d", err, errs.ExitInterrupted)
	}
}

// linkWeg links the test binary as dir/weg and returns the link.
func linkWeg(t *testing.T, dir string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	weg := filepath.Join(dir, "weg")
	if err = os.Symlink(self, weg); err != nil {
		t.Fatal(err)
	}
	return weg
}

// writeFiles writes each file under dir, creating its directories.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// readUntil reads f until what it read contains want or a read fails.
func readUntil(f *os.File, want string) (string, bool) {
	var got []byte
	buf := make([]byte, 256)
	for !strings.Contains(string(got), want) {
		n, err := f.Read(buf)
		got = append(got, buf[:n]...)
		if err != nil {
			return string(got), strings.Contains(string(got), want)
		}
	}
	return string(got), true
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
