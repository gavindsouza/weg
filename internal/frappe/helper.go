package frappe

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
)

//go:embed helper/weg_helper.py
var helperSource []byte

// helperName is the file name the helper is installed under.
const helperName = "weg_helper.py"

// InstallHelper writes the embedded helper to
// <cacheDir>/weg/helper/<hash>/weg_helper.py and returns that path. The
// hash is the first 16 hex digits of the source's SHA-256, and the file is
// alone in its directory because Python puts a script's directory on
// sys.path. A file that already holds the same bytes is reused. An empty
// cacheDir means the user's cache directory.
func InstallHelper(cacheDir string) (string, error) {
	if cacheDir == "" {
		dir, err := os.UserCacheDir()
		if err != nil {
			return "", errs.Failure(errs.CodeConfig, "find the cache directory for the helper", err)
		}
		cacheDir = dir
	}
	sum := sha256.Sum256(helperSource)
	dir := filepath.Join(cacheDir, "weg", "helper", hex.EncodeToString(sum[:])[:16])
	path := filepath.Join(dir, helperName)
	current, err := os.ReadFile(filepath.Clean(path))
	if err == nil && bytes.Equal(current, helperSource) {
		return path, nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", errs.Failure(errs.CodeConfig, "read the installed helper "+path, err)
	}
	if err := fsutil.MkdirAll(dir); err != nil {
		return "", errs.Failure(errs.CodeConfig, "install the helper", err)
	}
	if err := fsutil.AtomicWrite(path, helperSource, 0o600); err != nil {
		return "", errs.Failure(errs.CodeConfig, "install the helper", err)
	}
	return path, nil
}
