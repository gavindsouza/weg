package services

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
)

// SocketPath returns the unix socket process-compose serves the bench at
// benchDir on: <bench>/.weg/run/pc.sock when that fits the platform's
// limit, else <runtime dir>/weg-<uid>/<hash of the bench path>.sock. The
// runtime dir is XDG_RUNTIME_DIR, else TMPDIR, else /tmp, read through
// getenv. The fallback directory is created with mode 0700 and refused when
// another user owns it or it is not a plain directory.
func SocketPath(benchDir string, getenv func(string) string) (string, error) {
	abs, err := filepath.Abs(benchDir)
	if err != nil {
		return "", errs.Failure(errs.CodeFailure, "resolve the bench directory", err)
	}
	inBench := filepath.Join(abs, ".weg", "run", "pc.sock")
	if len(inBench) <= socketPathMax {
		return inBench, nil
	}
	base := getenv("XDG_RUNTIME_DIR")
	if base == "" {
		base = getenv("TMPDIR")
	}
	if base == "" {
		base = "/tmp"
	}
	uid := os.Getuid()
	dir := filepath.Join(base, "weg-"+strconv.Itoa(uid))
	sum := sha256.Sum256([]byte(abs))
	sock := filepath.Join(dir, hex.EncodeToString(sum[:])[:16]+".sock")
	if len(sock) > socketPathMax {
		return "", errs.Failure(errs.CodeFailure, fmt.Sprintf(
			"the socket path %s is %d bytes, over the limit of %d; shorten the bench path or set XDG_RUNTIME_DIR",
			sock, len(sock), socketPathMax), nil)
	}
	if err := privateDir(dir, uid); err != nil {
		return "", err
	}
	return sock, nil
}

// privateDir creates dir when missing and makes sure uid owns it and only
// uid can enter it.
func privateDir(dir string, uid int) error {
	if err := fsutil.MkdirAll(dir); err != nil {
		return errs.Failure(errs.CodeFailure, "create the socket directory", err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return errs.Failure(errs.CodeFailure, "inspect the socket directory", err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok || int(st.Uid) != uid {
		return errs.Failure(errs.CodeFailure, fmt.Sprintf(
			"%s is not a directory owned by uid %d; remove it or set XDG_RUNTIME_DIR", dir, uid), nil)
	}
	if info.Mode().Perm() == 0o700 {
		return nil
	}
	if err := fsutil.Chmod(dir, 0o700); err != nil {
		return errs.Failure(errs.CodeFailure, "restrict the socket directory", err)
	}
	return nil
}
