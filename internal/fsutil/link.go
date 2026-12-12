package fsutil

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Symlink makes link a symbolic link to target, creating link's parent
// directories. A link or file already at link is replaced atomically: the
// new link is made under a temporary name beside it and renamed over it. A
// directory at link is left alone and the call fails.
func Symlink(target, link string) error {
	dir := filepath.Dir(link)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}
	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		return fmt.Errorf("name a temporary link: %w", err)
	}
	tmp := filepath.Join(dir, "."+filepath.Base(link)+".tmp-"+hex.EncodeToString(suffix))
	if err := os.Symlink(target, tmp); err != nil {
		return fmt.Errorf("link %s to %s: %w", tmp, target, err)
	}
	if err := os.Rename(tmp, link); err != nil {
		err = fmt.Errorf("rename link to %s: %w", link, err)
		if rmErr := os.Remove(tmp); rmErr != nil {
			err = errors.Join(err, fmt.Errorf("remove temporary link: %w", rmErr))
		}
		return err
	}
	return nil
}
