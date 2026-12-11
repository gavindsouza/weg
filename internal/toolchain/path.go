package toolchain

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/gavindsouza/weg/internal/fsutil"
)

// PrependPath puts BinDir at the front of PATH when that directory exists
// and PATH does not already hold it, so the tools weg installed are found
// before any other copy. It adds no other directory: in particular never
// one of Nix's, which a user puts on PATH through Nix's own profile script.
func PrependPath(getenv func(string) string, setenv func(string, string) error) error {
	bin, err := BinDir(getenv)
	if err != nil {
		return err
	}
	if !fsutil.DirExists(bin) {
		return nil
	}
	current := getenv("PATH")
	for _, dir := range filepath.SplitList(current) {
		if dir != "" && filepath.Clean(dir) == bin {
			return nil
		}
	}
	next := bin
	if current != "" {
		next = strings.Join([]string{bin, current}, string(os.PathListSeparator))
	}
	if err := setenv("PATH", next); err != nil {
		return fmt.Errorf("set PATH: %w", err)
	}
	return nil
}
