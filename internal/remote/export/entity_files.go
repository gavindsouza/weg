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

// WriteEntity writes an entity to disk as EntityFiles splits it: its JSON
// and sibling files, removing the siblings of code fields that are empty.
// It knows no Password fields of the entity's live meta, so it leaves out
// only what the registry declares. It refuses a FilePath that
// CheckExportPath rejects.
func WriteEntity(baseDir string, entity site.Entity) error {
	if err := CheckExportPath(entity.FilePath); err != nil {
		return err
	}
	files, removed, err := EntityFiles(entity.Type, entity.FilePath, entity.Data, nil)
	if err != nil {
		return err
	}
	for _, f := range files {
		if err := WriteFile(baseDir, f.Path, f.Data); err != nil {
			return err
		}
	}
	for _, p := range removed {
		if err := RemoveLeftover(baseDir, p); err != nil {
			return fmt.Errorf("failed to remove %s: %w", p, err)
		}
	}
	return nil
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
