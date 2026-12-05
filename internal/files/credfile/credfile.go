// Package credfile decodes and updates the TOML credentials files.
package credfile

import (
	"bytes"
	"fmt"
	"os"

	"github.com/BurntSushi/toml"

	"github.com/gavindsouza/weg/internal/fsutil"
)

// Decode decodes TOML data into v.
func Decode(data []byte, v any) error {
	if err := toml.Unmarshal(data, v); err != nil {
		return fmt.Errorf("decode credentials: %w", err)
	}
	return nil
}

// UpdateTable rewrites one top-level key of the TOML file at path and keeps every other key.
// A nil value removes the key. An existing file keeps its permission bits; a new one gets perm.
// A file that does not parse is refused rather than overwritten.
func UpdateTable(path, key string, value any, perm os.FileMode) error {
	doc := map[string]any{}
	if data, readErr := os.ReadFile(path); readErr == nil {
		if _, err := toml.Decode(string(data), &doc); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		if info, err := os.Stat(path); err == nil {
			perm = info.Mode().Perm()
		}
	} else if !os.IsNotExist(readErr) {
		return fmt.Errorf("read %s: %w", path, readErr)
	}
	if value == nil {
		delete(doc, key)
	} else {
		doc[key] = value
	}
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(doc); err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	return fsutil.AtomicWrite(path, buf.Bytes(), perm)
}
