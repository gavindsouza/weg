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
	fullPath, err := ExportFilePath(baseDir, entity.FilePath)
	if err != nil {
		return err
	}

	data, err := json.MarshalIndent(entity.Data, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal entity: %w", err)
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
