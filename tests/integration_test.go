/*
Copyright © 2025 Gavin <me@gavv.in>

Integration tests for weg CLI workflows.
These tests verify that multiple packages work correctly together.
*/
package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/creds"
	"github.com/gavindsouza/weg/internal/remote/export"
	remote "github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/remote/workspace"
)

// Note: state package has State, AppState, SiteState types
// config package has DetectContext, Context types

// TestRemoteSiteSetupWorkflow tests the complete workflow of setting up a remote site clone
func TestRemoteSiteSetupWorkflow(t *testing.T) {
	tmpDir := t.TempDir()

	// Step 1: Create site config
	siteConfig := remote.NewSiteConfig("https://test.frappe.cloud", "test-project")
	siteConfig.Site.Frappe.Version = "15.0.0"

	if err := siteConfig.Save(tmpDir); err != nil {
		t.Fatalf("Failed to save site config: %v", err)
	}

	// Step 2: Verify directory is recognized as remote site
	if !remote.IsRemoteSite(tmpDir) {
		t.Error("Directory should be recognized as remote site after config is saved")
	}

	// Step 3: Save credentials
	m := creds.New(creds.Options{
		Getenv:    func(string) string { return "" },
		ConfigDir: t.TempDir(),
		Keyring:   noKeyring{t},
	})
	if err := m.SaveExport(tmpDir, "test-key-12345", creds.Secret("test-secret-67890")); err != nil {
		t.Fatalf("Failed to save credentials: %v", err)
	}

	// Step 4: Load and verify everything works together
	loadedConfig, err := remote.LoadSiteConfig(tmpDir)
	if err != nil {
		t.Fatalf("Failed to load site config: %v", err)
	}

	loadedCreds, err := m.Lookup(t.Context(), creds.Request{
		Host: remote.ExtractHost(loadedConfig.Site.URL), ExportDir: tmpDir,
	})
	if err != nil {
		t.Fatalf("Failed to load credentials: %v", err)
	}

	// Verify config values
	if loadedConfig.Site.URL != "https://test.frappe.cloud" {
		t.Errorf("Config URL mismatch: got %s", loadedConfig.Site.URL)
	}
	if loadedConfig.Site.Frappe.Version != "15.0.0" {
		t.Errorf("Frappe version mismatch: got %s", loadedConfig.Site.Frappe.Version)
	}

	// Verify credentials
	if loadedCreds.Key != "test-key-12345" || loadedCreds.Secret.Reveal() != "test-secret-67890" {
		t.Errorf("Credentials mismatch: got key %s", loadedCreds.Key)
	}

	// Step 5: Ensure gitignore is created and protects credentials
	if err := export.WriteStateIgnore(tmpDir); err != nil {
		t.Fatalf("Failed to ensure gitignore: %v", err)
	}

	gitignorePath := filepath.Join(tmpDir, ".weg", ".gitignore")
	gitignoreContent, err := os.ReadFile(gitignorePath)
	if err != nil {
		t.Fatalf("Failed to read gitignore: %v", err)
	}
	if !strings.Contains(string(gitignoreContent), "credentials.toml") {
		t.Error("Gitignore should protect credentials.toml")
	}
}

// noKeyring fails the test that reaches it: an export's own credentials
// are read without the keyring.
type noKeyring struct{ t *testing.T }

func (k noKeyring) Get(string, string) (string, error) {
	k.t.Fatal("the keyring was called")
	return "", nil
}

func (k noKeyring) Set(string, string, string) error {
	k.t.Fatal("the keyring was called")
	return nil
}

func (k noKeyring) Delete(string, string) error {
	k.t.Fatal("the keyring was called")
	return nil
}

// TestWorkspaceExpandCollapseWorkflow tests the workspace expansion and state tracking workflow
func TestWorkspaceExpandCollapseWorkflow(t *testing.T) {
	tmpDir := t.TempDir()

	// Step 1: Create initial workspace state
	wsState := &workspace.WorkspaceState{
		Files: make(map[string]workspace.FileState),
	}

	// Step 2: Add a tracked file
	workspacePath := filepath.Join(export.WorkspaceDir, "server_scripts", "test_script.py")
	wsState.Files[workspacePath] = workspace.FileState{
		Source:         "entities/Server Script/test_script.json",
		Field:          "script",
		ExpandedAt:     time.Now(),
		SourceMtime:    time.Now(),
		WorkspaceMtime: time.Now(),
	}

	// Step 3: Save state
	if err := wsState.Save(tmpDir); err != nil {
		t.Fatalf("Failed to save workspace state: %v", err)
	}

	// Step 4: Load state and verify
	loadedState, err := workspace.LoadState(tmpDir)
	if err != nil {
		t.Fatalf("Failed to load workspace state: %v", err)
	}

	if len(loadedState.Files) != 1 {
		t.Errorf("Expected 1 file in state, got %d", len(loadedState.Files))
	}

	fileState, exists := loadedState.Files[workspacePath]
	if !exists {
		t.Error("Expected file state to exist")
	}
	if fileState.Field != "script" {
		t.Errorf("Expected field 'script', got %s", fileState.Field)
	}
}

// TestCodeFieldMapping tests that code field mappings work correctly
func TestCodeFieldMapping(t *testing.T) {
	tests := []struct {
		entityType string
		field      string
		wantExt    string
		wantLang   string
	}{
		{"server_script", "script", ".py", "python"},
		{"client_script", "script", ".js", "javascript"},
		{"report", "report_script", ".py", "python"},
		{"report", "javascript", ".js", "javascript"},
		{"report", "query", ".sql", "sql"},
		{"print_format", "html", ".html", "html"},
		{"print_format", "css", ".css", "css"},
	}

	for _, tt := range tests {
		t.Run(tt.entityType+"/"+tt.field, func(t *testing.T) {
			cf := workspace.GetCodeFieldForEntity(tt.entityType, tt.field)
			if cf == nil {
				t.Fatalf("Expected code field for %s/%s", tt.entityType, tt.field)
			}
			if cf.Extension != tt.wantExt {
				t.Errorf("Extension = %s, want %s", cf.Extension, tt.wantExt)
			}
			if cf.Language != tt.wantLang {
				t.Errorf("Language = %s, want %s", cf.Language, tt.wantLang)
			}
		})
	}
}
