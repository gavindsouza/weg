package workspace

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/remote/export"
)

// gitignoreBlock is appended to an export's .gitignore so the expanded
// workspace is never committed.
const gitignoreBlock = "\n# Expanded workspace for code editing\n" + export.WorkspaceDir + "/\n"

// preCommitConfig is the .pre-commit-config.yaml a clone starts with.
const preCommitConfig = `# Pre-commit hooks for weg workspace
# Install with: pre-commit install

repos:
  # Collapse workspace before commit
  - repo: local
    hooks:
      - id: weg-workspace-collapse
        name: Collapse weg workspace
        entry: weg workspace collapse
        language: system
        pass_filenames: false
        files: ^weg_workspace/

  # Python linting with ruff
  - repo: https://github.com/astral-sh/ruff-pre-commit
    rev: v0.4.4
    hooks:
      - id: ruff
        files: ^weg_workspace/.*\.py$
        args: [--fix]
      - id: ruff-format
        files: ^weg_workspace/.*\.py$
`

// Init sets up the workspace of the export at dir: it creates the workspace
// directory, adds it to .gitignore unless the file already mentions it, and
// writes a .pre-commit-config.yaml when there is none. Each step runs even
// when an earlier one fails, and the error joins every failure.
func Init(dir string) error {
	return errors.Join(
		fsutil.MkdirAll(filepath.Join(dir, export.WorkspaceDir)),
		ignoreWorkspace(filepath.Join(dir, ".gitignore")),
		writePreCommitConfig(filepath.Join(dir, ".pre-commit-config.yaml")),
	)
}

// ignoreWorkspace appends the workspace block to the .gitignore at path,
// keeping the file's permission bits, unless the file already names the
// workspace directory. A missing file is created with mode 0644.
func ignoreWorkspace(path string) error {
	perm := fs.FileMode(0o644)
	var content string
	switch info, err := os.Stat(path); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return fmt.Errorf("stat %s: %w", path, err)
	default:
		perm = info.Mode().Perm()
		data, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		content = string(data)
	}

	if strings.Contains(content, export.WorkspaceDir) {
		return nil
	}
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	if err := fsutil.AtomicWrite(path, []byte(content+gitignoreBlock), perm); err != nil {
		return fmt.Errorf("add the workspace to %s: %w", path, err)
	}
	return nil
}

// writePreCommitConfig writes the starting pre-commit configuration to path
// unless a file is already there.
func writePreCommitConfig(path string) error {
	_, err := os.Stat(path)
	if err == nil {
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("stat %s: %w", path, err)
	}
	if err := fsutil.AtomicWrite(path, []byte(preCommitConfig), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
