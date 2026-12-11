/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package site

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNewSiteConfig(t *testing.T) {
	config := NewSiteConfig("https://test.frappe.cloud", "test-site")

	if config.Site.URL != "https://test.frappe.cloud" {
		t.Errorf("expected URL https://test.frappe.cloud, got %s", config.Site.URL)
	}

	if config.Site.Name != "test-site" {
		t.Errorf("expected name test-site, got %s", config.Site.Name)
	}

	if config.Site.Auth.Method != "api_key" {
		t.Errorf("expected auth method api_key, got %s", config.Site.Auth.Method)
	}

	// Check default modules
	if _, exists := config.Modules["Custom"]; !exists {
		t.Error("expected Custom module to exist")
	}
	if _, exists := config.Modules["_"]; !exists {
		t.Error("expected _ (catch-all) module to exist")
	}

	// Check default entity sync settings
	if !config.Sync.Entities.DocType {
		t.Error("expected DocType sync to be enabled by default")
	}
	if !config.Sync.Entities.CustomField {
		t.Error("expected CustomField sync to be enabled by default")
	}
	if config.Sync.Entities.Workspace {
		t.Error("expected Workspace sync to be disabled by default")
	}
}

func TestSiteConfigSaveAndLoad(t *testing.T) {
	tmpDir := t.TempDir()

	// Create and save config
	config := NewSiteConfig("https://test.frappe.cloud", "test-site")
	config.Site.Frappe.Version = "15.0.0"
	config.Sync.LastSync = time.Now()

	if err := config.Save(tmpDir); err != nil {
		t.Fatalf("failed to save config: %v", err)
	}

	// Verify file exists
	configPath := filepath.Join(tmpDir, ".weg", "site.toml")
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		t.Fatal("config file was not created")
	}

	// Load and verify
	loaded, err := LoadSiteConfig(tmpDir)
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	if loaded.Site.URL != config.Site.URL {
		t.Errorf("URL mismatch: expected %s, got %s", config.Site.URL, loaded.Site.URL)
	}

	if loaded.Site.Frappe.Version != "15.0.0" {
		t.Errorf("Frappe version mismatch: expected 15.0.0, got %s", loaded.Site.Frappe.Version)
	}
}

func TestIsRemoteSite(t *testing.T) {
	tmpDir := t.TempDir()

	// Initially should not be a remote site
	if IsRemoteSite(tmpDir) {
		t.Error("empty directory should not be a remote site")
	}

	// Create config
	config := NewSiteConfig("https://test.frappe.cloud", "test")
	if err := config.Save(tmpDir); err != nil {
		t.Fatalf("failed to save config: %v", err)
	}

	// Now should be a remote site
	if !IsRemoteSite(tmpDir) {
		t.Error("directory with .weg/site.toml should be a remote site")
	}
}

func TestExtractHost(t *testing.T) {
	tests := []struct {
		url      string
		expected string
	}{
		{"https://mysite.frappe.cloud", "mysite.frappe.cloud"},
		{"http://localhost:8000", "localhost"},
		{"https://test.example.com/path", "test.example.com"},
		{"mysite.frappe.cloud", "mysite.frappe.cloud"},
	}

	for _, tt := range tests {
		result := ExtractHost(tt.url)
		if result != tt.expected {
			t.Errorf("ExtractHost(%s) = %s, expected %s", tt.url, result, tt.expected)
		}
	}
}
