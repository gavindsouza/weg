package services

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/procs"
	"github.com/gavindsouza/weg/internal/iostreams"
)

const benchToml = `[bench]
name = "bench"

[frappe]
version = "15"
database = "mariadb"

[apps.frappe]
url = "https://github.com/frappe/frappe"
branch = "version-15"

[apps.erpnext]
url = "https://github.com/frappe/erpnext"
branch = "version-15"

[[sites]]
name = "a.localhost"
apps = ["frappe"]

[[sites]]
name = "b.localhost"
default = true
apps = ["frappe", "erpnext"]
`

// The pid lies above every pid_max, so no real process carries it.
const fakeList = `[{"name":"web","status":"Running","pid":1073741900}]`

const fakeVersion = "Process Compose\nVersion:        v1.124.0\n"

var shortDirs atomic.Int64

// newBench makes a bench under /tmp, short enough for its in-bench socket
// path, changes into it and returns its physical path, the form the
// project root takes: on macOS /tmp is a symlink to /private/tmp. Only
// apps/frappe and a.localhost exist.
func newBench(t *testing.T) string {
	t.Helper()
	dir := fmt.Sprintf("/tmp/wclisvc-%d-%d", os.Getpid(), shortDirs.Add(1))
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	writeFiles(t, dir, map[string]string{
		"weg.toml":                           benchToml,
		"apps/frappe/frappe/__init__.py":     "",
		"sites/a.localhost/site_config.json": "{}",
	})
	t.Chdir(dir)
	return dir
}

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

// syncBuffer is a buffer a command may write while the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// testFactory returns a Factory with buffer streams that may be written
// while the test reads them.
func testFactory() (*cmdutil.Factory, *syncBuffer, *syncBuffer) {
	ios, _, _, _ := iostreams.Test()
	out, errOut := &syncBuffer{}, &syncBuffer{}
	ios.Out, ios.ErrOut = out, errOut
	return &cmdutil.Factory{
		IOStreams: ios,
		Getenv:    func(string) string { return "" },
		Chatter:   func() cmdutil.Chatter { return cmdutil.Chatter{} },
	}, out, errOut
}

// execute runs cmd with args the way the root does and returns its error.
func execute(t *testing.T, cmd *cobra.Command, args ...string) error {
	t.Helper()
	cmd.SetArgs(args)
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SilenceUsage = true
	return cmd.ExecuteContext(t.Context())
}

func wantExit(t *testing.T, err error, code int) {
	t.Helper()
	if got := errs.ExitCode(err); got != code {
		t.Fatalf("exit %d (%v), want %d", got, err, code)
	}
}

// listen makes something answer on the bench's socket and records it as
// the socket of a running bench.
func listen(t *testing.T, dir string) {
	t.Helper()
	sock := filepath.Join(dir, ".weg", "run", "pc.sock")
	if err := os.MkdirAll(filepath.Dir(sock), 0o755); err != nil {
		t.Fatal(err)
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	err = procs.Update(dir, func(rec *procs.Record) error {
		rec.Socket = sock
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
