package services

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// shortDirs numbers the directories shortDir makes in this process.
var shortDirs atomic.Int64

// shortDir returns a fresh directory directly under /tmp, short enough to
// hold a socket whatever TMPDIR the test runs with, which t.TempDir is not.
func shortDir(t *testing.T) string {
	t.Helper()
	dir := fmt.Sprintf("/tmp/wsvc-%d-%d", os.Getpid(), shortDirs.Add(1))
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func envOf(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

// deepBench returns a bench directory whose in-bench socket path is over
// the platform limit.
func deepBench(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), strings.Repeat("d", 60), strings.Repeat("e", 60))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if n := len(filepath.Join(dir, ".weg", "run", "pc.sock")); n <= socketPathMax {
		t.Fatalf("bench socket path is %d bytes, want over %d", n, socketPathMax)
	}
	return dir
}

func TestSocketPathInBench(t *testing.T) {
	bench := filepath.Join(shortDir(t), "b")
	sock, err := SocketPath(bench, envOf(nil))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(bench, ".weg", "run", "pc.sock"); sock != want {
		t.Errorf("SocketPath = %q, want %q", sock, want)
	}
}

// The socket keys on the project root, not the bench inside it.
func TestSocketPathKeyedOnRoot(t *testing.T) {
	root := filepath.Join(shortDir(t), "p")
	f := fakeRunner("^")
	b := Bench{Root: root, Dir: filepath.Join(root, ".weg", "bench")}
	if _, err := Start(t.Context(), f, b, sleepSpec("a"), StartOptions{Getenv: envOf(nil)}); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, ".weg", "run", "pc.sock")
	assertSocketFlags(t, f, want)
	sock, err := SocketPath(root, envOf(nil))
	if err != nil || sock != want {
		t.Errorf("SocketPath(root) = %q, %v; want %q", sock, err, want)
	}
}

func TestSocketPathFallback(t *testing.T) {
	bench := deepBench(t)
	runtime := shortDir(t)
	sock, err := SocketPath(bench, envOf(map[string]string{"XDG_RUNTIME_DIR": runtime}))
	if err != nil {
		t.Fatal(err)
	}
	if len(sock) > socketPathMax {
		t.Errorf("fallback socket %q is %d bytes, over %d", sock, len(sock), socketPathMax)
	}
	dir := filepath.Dir(sock)
	if want := filepath.Join(runtime, "weg-"+strconv.Itoa(os.Getuid())); dir != want {
		t.Errorf("socket directory = %q, want %q", dir, want)
	}
	if base := filepath.Base(sock); len(base) != len("0123456789abcdef.sock") {
		t.Errorf("socket name %q is not 16 hex digits and .sock", base)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Errorf("socket directory mode = %o, want 700", got)
	}
	// The same bench always gets the same socket; another bench another.
	again, err := SocketPath(bench, envOf(map[string]string{"XDG_RUNTIME_DIR": runtime}))
	if err != nil || again != sock {
		t.Errorf("second SocketPath = %q, %v; want %q", again, err, sock)
	}
	other, err := SocketPath(bench+"x", envOf(map[string]string{"XDG_RUNTIME_DIR": runtime}))
	if err != nil || other == sock {
		t.Errorf("another bench got %q, %v", other, err)
	}
}

func TestSocketPathFallbackOrder(t *testing.T) {
	bench := deepBench(t)
	tmp := shortDir(t)
	sock, err := SocketPath(bench, envOf(map[string]string{"TMPDIR": tmp}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sock, tmp+"/weg-") {
		t.Errorf("without XDG_RUNTIME_DIR the socket is %q, want it under TMPDIR %q", sock, tmp)
	}
}

func TestSocketPathRefusesForeignDirectory(t *testing.T) {
	bench := deepBench(t)
	runtime := shortDir(t)
	// A file where the directory should be is refused, as a directory of
	// another user would be.
	blocker := filepath.Join(runtime, "weg-"+strconv.Itoa(os.Getuid()))
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := SocketPath(bench, envOf(map[string]string{"XDG_RUNTIME_DIR": runtime})); err == nil {
		t.Error("SocketPath accepted a file as its directory")
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), blocker); err != nil {
		t.Fatal(err)
	}
	if _, err := SocketPath(bench, envOf(map[string]string{"XDG_RUNTIME_DIR": runtime})); err == nil {
		t.Error("SocketPath accepted a symbolic link as its directory")
	}
}

func TestSocketPathTooLongEvenAsFallback(t *testing.T) {
	bench := deepBench(t)
	runtime := filepath.Join("/", strings.Repeat("r", socketPathMax))
	_, err := SocketPath(bench, envOf(map[string]string{"XDG_RUNTIME_DIR": runtime}))
	if err == nil || !strings.Contains(err.Error(), "over the limit") {
		t.Errorf("SocketPath = %v, want an error naming the limit", err)
	}
}
