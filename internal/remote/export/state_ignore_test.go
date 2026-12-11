package export

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureGitignore(t *testing.T) {
	tmpDir := t.TempDir()

	// Create .weg directory
	wegDir := filepath.Join(tmpDir, ".weg")
	if err := os.MkdirAll(wegDir, 0o755); err != nil {
		t.Fatalf("failed to create .weg directory: %v", err)
	}

	if err := WriteStateIgnore(tmpDir); err != nil {
		t.Fatalf("failed to ensure gitignore: %v", err)
	}

	// Verify .gitignore exists and contains credentials.toml
	gitignorePath := filepath.Join(wegDir, ".gitignore")
	content, err := os.ReadFile(gitignorePath)
	if err != nil {
		t.Fatalf("failed to read .gitignore: %v", err)
	}

	if string(content) == "" {
		t.Error("gitignore should not be empty")
	}

	// Check it contains credentials.toml
	if !strings.Contains(string(content), "credentials.toml") {
		t.Error("gitignore should contain credentials.toml")
	}
}
