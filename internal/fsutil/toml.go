package fsutil

import (
	"bytes"
	"fmt"
	"os"

	"github.com/BurntSushi/toml"
)

// UpdateTOMLTable rewrites one top-level key of the TOML file at path and keeps every other key.
// A nil value removes the key. An existing file keeps its permission bits; a new one gets perm.
// A file that does not parse is refused rather than overwritten.
func UpdateTOMLTable(path, key string, value any, perm os.FileMode) error {
	doc := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		if _, err := toml.Decode(string(data), &doc); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		if info, err := os.Stat(path); err == nil {
			perm = info.Mode().Perm()
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if value == nil {
		delete(doc, key)
	} else {
		doc[key] = value
	}
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(doc); err != nil {
		return err
	}
	return AtomicWrite(path, buf.Bytes(), perm)
}
