/*
Copyright © 2025 Gavin <me@gavv.in>

Writing fetched entities to their files in an export.
*/

package export

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/remote/site"
)

// WriteEntity writes an entity to disk. It refuses a FilePath that
// CheckExportPath rejects.
func WriteEntity(baseDir string, entity site.Entity) error {
	data, err := EncodeEntity(entity.Data)
	if err != nil {
		return err
	}
	return WriteFile(baseDir, entity.FilePath, data)
}

// EncodeEntity encodes an entity's data as its export file holds it.
func EncodeEntity(data map[string]any) ([]byte, error) {
	out, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("failed to marshal entity: %w", err)
	}
	return out, nil
}

// WriteFile writes data to rel under baseDir, creating its parent
// directories. It refuses a rel that CheckExportPath rejects.
func WriteFile(baseDir, rel string, data []byte) error {
	fullPath, err := ExportFilePath(baseDir, rel)
	if err != nil {
		return err
	}
	// AtomicWrite creates the parent directories as well.
	if err := fsutil.AtomicWrite(fullPath, data, 0o644); err != nil {
		return fmt.Errorf("failed to write file %s: %w", fullPath, err)
	}
	return nil
}

// SnakeCase converts a string to snake_case
func SnakeCase(s string) string {
	// Simple conversion: lowercase and replace spaces with underscores
	s = strings.ToLower(s)
	s = strings.ReplaceAll(s, " ", "_")
	s = strings.ReplaceAll(s, "-", "_")
	return s
}
