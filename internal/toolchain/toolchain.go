// Package toolchain finds the tools a weg project needs, devbox, uv and
// Nix, and installs devbox and uv into weg's own prefix on a machine that
// lacks them.
//
// An install downloads one pinned release archive over https, checks its
// sha256 against pins.json before anything is written, and writes the one
// binary it holds to BinDir. weg never installs Nix: its installer needs
// root to create /nix and edits shell profile files, so weg prints the
// official command instead. Nothing here asks for elevated rights, edits a
// shell profile or writes outside the prefix.
package toolchain

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

// Tool names a tool weg checks for.
type Tool string

// The tools a project needs.
const (
	Devbox Tool = "devbox"
	UV     Tool = "uv"
	Nix    Tool = "nix"
)

// Tools lists every tool in the order weg reports them.
var Tools = []Tool{Nix, Devbox, UV}

// downloadTimeout bounds one whole download, archive and redirects.
const downloadTimeout = 10 * time.Minute

// Env is what the package reads from the machine. Tests replace each part.
type Env struct {
	Getenv   func(string) string
	LookPath func(string) (string, error)
	Stat     func(string) (fs.FileInfo, error)
	HTTP     *http.Client
	GOOS     string
	GOARCH   string
}

// DefaultEnv reads the real environment, PATH and file system.
func DefaultEnv() Env {
	return Env{
		Getenv:   os.Getenv,
		LookPath: run.LookPath,
		Stat:     os.Stat,
		HTTP:     &http.Client{Timeout: downloadTimeout},
		GOOS:     runtime.GOOS,
		GOARCH:   runtime.GOARCH,
	}
}

// Prefix is the directory weg installs tools under: $XDG_DATA_HOME/weg/tools,
// else $HOME/.local/share/weg/tools. A relative value counts as unset, as
// the XDG base directory specification says.
func Prefix(getenv func(string) string) (string, error) {
	if dir := getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "weg", "tools"), nil
	}
	if home := getenv("HOME"); filepath.IsAbs(home) {
		return filepath.Join(home, ".local", "share", "weg", "tools"), nil
	}
	return "", errs.Failure(errs.CodeConfig,
		"no place to install tools: neither XDG_DATA_HOME nor HOME is an absolute path", nil)
}

// BinDir is the directory under Prefix that holds the installed binaries.
func BinDir(getenv func(string) string) (string, error) {
	prefix, err := Prefix(getenv)
	if err != nil {
		return "", err
	}
	return filepath.Join(prefix, "bin"), nil
}
