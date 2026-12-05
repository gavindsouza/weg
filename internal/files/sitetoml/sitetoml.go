// Package sitetoml reads and writes an export's .weg/site.toml.
package sitetoml

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"

	"github.com/gavindsouza/weg/internal/fsutil"
)

// path returns the site.toml path of the export at dir.
func path(dir string) string {
	return filepath.Join(dir, ".weg", "site.toml")
}

// Load decodes the .weg/site.toml of the export at dir into v.
func Load(dir string, v any) error {
	data, err := os.ReadFile(path(dir))
	if err != nil {
		return fmt.Errorf("failed to read site config: %w", err)
	}
	if err := toml.Unmarshal(data, v); err != nil {
		return fmt.Errorf("failed to parse site config: %w", err)
	}
	return nil
}

// Save encodes v as TOML and writes it atomically to the .weg/site.toml of
// the export at dir, creating .weg when it is missing.
func Save(dir string, v any) error {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(v); err != nil {
		return fmt.Errorf("failed to write site config: %w", err)
	}
	if err := fsutil.AtomicWrite(path(dir), buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("failed to write site config: %w", err)
	}
	return nil
}
