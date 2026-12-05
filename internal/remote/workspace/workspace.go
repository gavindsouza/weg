/*
Copyright © 2025 Gavin <me@gavv.in>

Workspace state: which expanded files exist and the sync point each one
was last agreed at.
*/

// Package workspace keeps an export's expanded workspace, the editable copies
// of code fields under weg_workspace/, in step with the entity JSONs that
// clone and pull write. It sets the workspace up after a clone and refreshes
// it after a pull rewrites the JSONs.
package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/remote/export"
)

// CodeField represents a field in a JSON entity that contains code
type CodeField struct {
	EntityType string // e.g., "server_script", "client_script"
	Field      string // e.g., "script", "report_script"
	Extension  string // e.g., ".py", ".js"
	Language   string // e.g., "python", "javascript"
	SubDir     string // e.g., "server_scripts", "client_scripts"
}

// CodeFields defines all extractable code fields
var CodeFields = []CodeField{
	{EntityType: "server_script", Field: "script", Extension: ".py", Language: "python", SubDir: "server_scripts"},
	{EntityType: "client_script", Field: "script", Extension: ".js", Language: "javascript", SubDir: "client_scripts"},
	{EntityType: "report", Field: "report_script", Extension: ".py", Language: "python", SubDir: "reports"},
	{EntityType: "report", Field: "javascript", Extension: ".js", Language: "javascript", SubDir: "reports"},
	{EntityType: "report", Field: "query", Extension: ".sql", Language: "sql", SubDir: "reports"},
	{EntityType: "print_format", Field: "html", Extension: ".html", Language: "html", SubDir: "print_formats"},
	{EntityType: "print_format", Field: "css", Extension: ".css", Language: "css", SubDir: "print_formats"},
}

// FileState tracks the state of an expanded file
type FileState struct {
	Source         string    `json:"source"`              // Path to source JSON file
	Field          string    `json:"field"`               // Field name in JSON
	ExpandedAt     time.Time `json:"expanded_at"`         // When the file was expanded
	SourceMtime    time.Time `json:"source_mtime"`        // Source file mtime at expansion
	WorkspaceMtime time.Time `json:"workspace_mtime"`     // Workspace file mtime at expansion
	BaseHash       string    `json:"base_hash,omitempty"` // Hash of the code at the last expand/collapse sync point
}

// HashContent returns the hex-encoded SHA-256 of a code snippet. It is the
// hash recorded in FileState.BaseHash.
func HashContent(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// WorkspaceState tracks all expanded files
type WorkspaceState struct {
	Files map[string]FileState `json:"files"` // workspace path -> state
}

// LoadState loads the workspace state from disk
func LoadState(baseDir string) (*WorkspaceState, error) {
	statePath := filepath.Join(baseDir, export.WorkspaceStateFile)

	data, err := os.ReadFile(filepath.Clean(statePath))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return &WorkspaceState{Files: make(map[string]FileState)}, nil
		}
		return nil, fmt.Errorf("failed to read state file: %w", err)
	}

	var state WorkspaceState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("failed to parse state file: %w", err)
	}

	if state.Files == nil {
		state.Files = make(map[string]FileState)
	}

	return &state, nil
}

// Save saves the workspace state to disk
func (s *WorkspaceState) Save(baseDir string) error {
	statePath := filepath.Join(baseDir, export.WorkspaceStateFile)

	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal state: %w", err)
	}

	// AtomicWrite creates the .weg directory when it is missing.
	if err := fsutil.AtomicWrite(statePath, data, 0o644); err != nil {
		return fmt.Errorf("failed to write state file: %w", err)
	}

	return nil
}

// FileStatus represents the sync status of a workspace file
type FileStatus int

const (
	StatusSynced         FileStatus = iota // No changes
	StatusModified                         // Workspace file modified
	StatusConflict                         // Both source and workspace modified
	StatusStale                            // Source JSON deleted
	StatusNew                              // New file in workspace (no source)
	StatusSourceModified                   // Source JSON modified, workspace has no local edits
)

// GetFileStatus determines the sync status of a workspace file.
//
// The comparison is content-aware: mtimes and recorded state can go stale
// (e.g. after `weg remote sync` rewrites every source JSON), so the actual
// code content decides. Identical content is always StatusSynced regardless
// of what the recorded hashes/mtimes claim. When the contents differ, the
// recorded BaseHash (the content both sides agreed on at the last
// expand/collapse) determines which side moved. Mtimes are only a fallback
// for legacy state entries that predate BaseHash.
func GetFileStatus(baseDir, workspacePath string, state FileState) (FileStatus, error) {
	sourcePath := filepath.Join(baseDir, state.Source)
	fullWorkspacePath := filepath.Join(baseDir, workspacePath)

	sourceInfo, err := os.Stat(sourcePath)
	if errors.Is(err, fs.ErrNotExist) {
		return StatusStale, nil
	}
	if err != nil {
		return StatusSynced, fmt.Errorf("stat source %s: %w", state.Source, err)
	}

	workspaceInfo, err := os.Stat(fullWorkspacePath)
	if errors.Is(err, fs.ErrNotExist) {
		return StatusNew, nil
	}
	if err != nil {
		return StatusSynced, fmt.Errorf("stat workspace file %s: %w", workspacePath, err)
	}

	sourceCode, srcOK := readSourceField(sourcePath, state.Field)
	workspaceCode, wsOK := readWorkspaceCode(fullWorkspacePath)
	contentKnown := srcOK && wsOK

	if contentKnown {
		if status, decided := contentStatus(sourceCode, workspaceCode, state.BaseHash); decided {
			return status, nil
		}
	}
	return mtimeStatus(sourceInfo, workspaceInfo, state, contentKnown), nil
}

// contentStatus compares the code on both sides. Byte-identical content is
// never a conflict, no matter how stale the recorded hashes or mtimes are.
// When the contents differ, the recorded base hash tells which side moved;
// without one, decided is false and the mtimes must decide.
func contentStatus(sourceCode, workspaceCode, baseHash string) (status FileStatus, decided bool) {
	if sourceCode == workspaceCode {
		return StatusSynced, true
	}
	if baseHash == "" {
		return StatusSynced, false
	}
	workspaceClean := HashContent(workspaceCode) == baseHash
	sourceClean := HashContent(sourceCode) == baseHash
	switch {
	case workspaceClean && !sourceClean:
		return StatusSourceModified, true
	case sourceClean && !workspaceClean:
		return StatusModified, true
	default:
		// Both sides diverged from the recorded base.
		return StatusConflict, true
	}
}

// mtimeStatus is the legacy fallback for state entries without a recorded
// base hash, or content that could not be read: it compares the mtimes with
// the ones recorded at the last sync point.
func mtimeStatus(sourceInfo, workspaceInfo fs.FileInfo, state FileState, contentKnown bool) FileStatus {
	sourceModified := sourceInfo.ModTime().After(state.SourceMtime.Add(time.Second))
	workspaceModified := workspaceInfo.ModTime().After(state.WorkspaceMtime.Add(time.Second))

	switch {
	case sourceModified && workspaceModified:
		return StatusConflict
	case workspaceModified:
		return StatusModified
	case sourceModified:
		return StatusSourceModified
	case contentKnown:
		// Contents differ but neither mtime moved: ambiguous, require an
		// explicit choice rather than silently overwriting either side.
		return StatusConflict
	default:
		return StatusSynced
	}
}

// readSourceField reads the code content of a field from a source JSON file.
// A missing field reads as empty content; unreadable or invalid JSON returns
// ok=false.
func readSourceField(sourcePath, field string) (code string, ok bool) {
	data, err := os.ReadFile(filepath.Clean(sourcePath))
	if err != nil {
		return "", false
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return "", false
	}
	code, _ = doc[field].(string)
	return code, true
}

// readWorkspaceCode reads a workspace file and strips the generated header,
// returning the bare code content.
func readWorkspaceCode(fullWorkspacePath string) (code string, ok bool) {
	data, err := os.ReadFile(filepath.Clean(fullWorkspacePath))
	if err != nil {
		return "", false
	}
	return stripHeader(string(data)), true
}

// GetCodeFieldForEntity returns the code field definition for an entity type and field
func GetCodeFieldForEntity(entityType, field string) *CodeField {
	for _, cf := range CodeFields {
		if cf.EntityType == entityType && cf.Field == field {
			return &cf
		}
	}
	return nil
}
