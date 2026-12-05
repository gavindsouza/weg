/*
Copyright © 2025 Gavin <me@gavv.in>

Remote site configuration handling.
Manages .weg/site.toml and .weg/credentials.toml files.
*/

package site

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gavindsouza/weg/internal/files/credfile"
	"github.com/gavindsouza/weg/internal/files/sitetoml"
)

// SiteConfig represents the .weg/site.toml configuration
type SiteConfig struct {
	Site     SiteInfo               `toml:"site"`
	Modules  map[string]ModuleInfo  `toml:"modules"`
	Sync     SyncSettings           `toml:"sync"`
	Versions map[string]VersionInfo `toml:"versions"`
}

// SiteInfo contains basic site information
type SiteInfo struct {
	URL      string             `toml:"url"`
	Name     string             `toml:"name"`
	ClonedAt time.Time          `toml:"cloned_at"`
	Auth     AuthInfo           `toml:"auth"`
	Frappe   FrappeInfo         `toml:"frappe"`
	Apps     map[string]AppInfo `toml:"apps"`
}

// AuthInfo contains authentication method (credentials stored separately)
type AuthInfo struct {
	Method string `toml:"method"` // "api_key", "password", "oauth"
}

// FrappeInfo contains Frappe version information
type FrappeInfo struct {
	Version string `toml:"version"`
}

// AppInfo contains installed app information
type AppInfo struct {
	Version string `toml:"version"`
}

// ModuleInfo contains module sync configuration
type ModuleInfo struct {
	App  string `toml:"app"`
	Sync bool   `toml:"sync"`
}

// SyncSettings contains sync configuration
type SyncSettings struct {
	LastSync time.Time          `toml:"last_sync"`
	Entities EntitySyncSettings `toml:"entities"`
	Exclude  ExcludeSettings    `toml:"exclude"`
}

// EntitySyncSettings controls which entity types to sync
type EntitySyncSettings struct {
	DocType        bool `toml:"doctype"`
	CustomField    bool `toml:"custom_field"`
	PropertySetter bool `toml:"property_setter"`
	ClientScript   bool `toml:"client_script"`
	ServerScript   bool `toml:"server_script"`
	Report         bool `toml:"report"`
	PrintFormat    bool `toml:"print_format"`
	Workspace      bool `toml:"workspace"`
	Notification   bool `toml:"notification"`
	Workflow       bool `toml:"workflow"`
	LetterHead     bool `toml:"letter_head"`
	WebTemplate    bool `toml:"web_template"`
	NumberCard     bool `toml:"number_card"`
	Dashboard      bool `toml:"dashboard"`
	DashboardChart bool `toml:"dashboard_chart"`
}

// ExcludeSettings contains exclusion patterns
type ExcludeSettings struct {
	Patterns []string `toml:"patterns"`
}

// VersionInfo tracks sync state for a file
type VersionInfo struct {
	Version  string    `toml:"version"`
	Modified time.Time `toml:"modified"`
}

// Credentials represents the .weg/credentials.toml file (gitignored)
type Credentials struct {
	Auth CredentialAuth `toml:"auth"`
}

// CredentialAuth contains actual credentials
type CredentialAuth struct {
	APIKey    string `toml:"api_key"`
	APISecret string `toml:"api_secret"`
	Username  string `toml:"username"`
	Password  string `toml:"password"`
}

// GlobalCredentials represents ~/.config/weg/credentials.toml
// Sites are keyed by hostname
type GlobalCredentials struct {
	Sites map[string]*CredentialAuth `toml:"site"`
}

// NewSiteConfig creates a new SiteConfig with sensible defaults
func NewSiteConfig(url, name string) *SiteConfig {
	return &SiteConfig{
		Site: SiteInfo{
			URL:      url,
			Name:     name,
			ClonedAt: time.Now(),
			Auth: AuthInfo{
				Method: "api_key",
			},
			Apps: make(map[string]AppInfo),
		},
		Modules: map[string]ModuleInfo{
			"Custom": {App: "_site", Sync: true},
			"_":      {App: "_site", Sync: true}, // Catch-all
		},
		Sync: SyncSettings{
			Entities: EntitySyncSettings{
				DocType:        true,
				CustomField:    true,
				PropertySetter: true,
				ClientScript:   true,
				ServerScript:   true,
				Report:         true,
				PrintFormat:    true,
				Workspace:      false, // Off by default
				Notification:   false, // Off by default
				Workflow:       true,
				LetterHead:     true,
				WebTemplate:    false,
				NumberCard:     false,
				Dashboard:      false,
				DashboardChart: false,
			},
			Exclude: ExcludeSettings{
				Patterns: []string{},
			},
		},
		Versions: make(map[string]VersionInfo),
	}
}

// LoadSiteConfig loads configuration from .weg/site.toml
func LoadSiteConfig(dir string) (*SiteConfig, error) {
	var config SiteConfig
	if err := sitetoml.Load(dir, &config); err != nil {
		return nil, err
	}
	return &config, nil
}

// Save writes the configuration to .weg/site.toml
func (c *SiteConfig) Save(dir string) error {
	return sitetoml.Save(dir, c)
}

// GlobalConfigDir returns the global config directory (~/.config/weg or $XDG_CONFIG_HOME/weg)
func GlobalConfigDir() (string, error) {
	if xdgConfig := os.Getenv("XDG_CONFIG_HOME"); xdgConfig != "" {
		return filepath.Join(xdgConfig, "weg"), nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find the home directory: %w", err)
	}

	return filepath.Join(home, ".config", "weg"), nil
}

// LoadCredentials loads credentials with hierarchy: env → local → global
func LoadCredentials(dir string) (*Credentials, error) {
	// Load site config to get the URL for global lookup
	config, _ := LoadSiteConfig(dir)
	var siteHost string
	if config != nil {
		siteHost = ExtractHost(config.Site.URL)
	}

	return LoadCredentialsForSite(dir, siteHost)
}

// LoadCredentialsForSite loads credentials with hierarchy: env → local → global (by hostname)
func LoadCredentialsForSite(dir string, siteHost string) (*Credentials, error) {
	if creds := envCredentials(); creds != nil {
		return creds, nil
	}
	if creds := localCredentials(dir); creds != nil {
		return creds, nil
	}
	if creds := globalCredentials(siteHost); creds != nil {
		return creds, nil
	}
	return nil, fmt.Errorf("no credentials found (checked: env, local .weg/credentials.toml, " +
		"global ~/.config/weg/credentials.toml)")
}

// envCredentials returns the credentials in WEG_API_KEY and WEG_API_SECRET,
// or nil unless both are set. They take priority over every file.
func envCredentials() *Credentials {
	apiKey := os.Getenv("WEG_API_KEY")
	apiSecret := os.Getenv("WEG_API_SECRET")
	if apiKey == "" || apiSecret == "" {
		return nil
	}
	return &Credentials{
		Auth: CredentialAuth{
			APIKey:    apiKey,
			APISecret: apiSecret,
		},
	}
}

// localCredentials returns the complete credentials in the export's
// .weg/credentials.toml, or nil when the file is missing, does not parse or
// lacks a key or secret.
func localCredentials(dir string) *Credentials {
	data, err := os.ReadFile(filepath.Clean(filepath.Join(dir, ".weg", "credentials.toml")))
	if err != nil {
		return nil
	}
	var creds Credentials
	if credfile.Decode(data, &creds) != nil {
		return nil
	}
	if creds.Auth.APIKey == "" || creds.Auth.APISecret == "" {
		return nil
	}
	return &creds
}

// globalCredentials returns the complete credentials stored for siteHost in
// the global credentials file, or nil when there is no host, the file is
// missing or does not parse, or the host's entry lacks a key or secret.
func globalCredentials(siteHost string) *Credentials {
	if siteHost == "" {
		return nil
	}
	globalDir, err := GlobalConfigDir()
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(filepath.Clean(filepath.Join(globalDir, "credentials.toml")))
	if err != nil {
		return nil
	}
	var globalCreds GlobalCredentials
	if credfile.Decode(data, &globalCreds) != nil {
		return nil
	}
	auth := globalCreds.Sites[siteHost]
	if auth == nil || auth.APIKey == "" || auth.APISecret == "" {
		return nil
	}
	return &Credentials{Auth: *auth}
}

// ExtractHost extracts hostname from a URL
func ExtractHost(urlStr string) string {
	// Simple extraction - handle common cases
	urlStr = strings.TrimPrefix(urlStr, "https://")
	urlStr = strings.TrimPrefix(urlStr, "http://")
	if idx := strings.Index(urlStr, "/"); idx != -1 {
		urlStr = urlStr[:idx]
	}
	if idx := strings.Index(urlStr, ":"); idx != -1 {
		urlStr = urlStr[:idx]
	}
	return urlStr
}

// Save writes credentials to .weg/credentials.toml
func (c *Credentials) Save(dir string) error {
	path := filepath.Join(dir, ".weg", "credentials.toml")
	if err := credfile.UpdateTable(path, "auth", c.Auth, 0o600); err != nil {
		return fmt.Errorf("failed to write credentials: %w", err)
	}
	return nil
}

// LoadGlobalCredentials loads the global credentials file
func LoadGlobalCredentials() (*GlobalCredentials, error) {
	globalDir, err := GlobalConfigDir()
	if err != nil {
		return nil, err
	}

	globalCredPath := filepath.Join(globalDir, "credentials.toml")
	data, err := os.ReadFile(filepath.Clean(globalCredPath))
	if err != nil {
		// Return empty if file doesn't exist
		if os.IsNotExist(err) {
			return &GlobalCredentials{Sites: make(map[string]*CredentialAuth)}, nil
		}
		return nil, fmt.Errorf("failed to read global credentials: %w", err)
	}

	var creds GlobalCredentials
	if err := credfile.Decode(data, &creds); err != nil {
		return nil, fmt.Errorf("failed to parse global credentials: %w", err)
	}

	if creds.Sites == nil {
		creds.Sites = make(map[string]*CredentialAuth)
	}

	return &creds, nil
}

// SaveGlobalCredentials saves credentials to the global config
func SaveGlobalCredentials(siteHost string, auth *CredentialAuth) error {
	globalDir, err := GlobalConfigDir()
	if err != nil {
		return err
	}

	// Load existing credentials
	creds, err := LoadGlobalCredentials()
	if err != nil {
		return err
	}

	// Add/update this site's credentials
	creds.Sites[siteHost] = auth

	return credfile.UpdateTable(filepath.Join(globalDir, "credentials.toml"), "site", creds.Sites, 0o600)
}

// HasGlobalCredentials checks if credentials exist globally for a site
func HasGlobalCredentials(siteHost string) bool {
	creds, err := LoadGlobalCredentials()
	if err != nil {
		return false
	}
	auth := creds.Sites[siteHost]
	return auth != nil && auth.APIKey != "" && auth.APISecret != ""
}

// RemoveGlobalCredentials removes credentials for a site from global config
func RemoveGlobalCredentials(siteHost string) error {
	creds, err := LoadGlobalCredentials()
	if err != nil {
		return err
	}

	if _, exists := creds.Sites[siteHost]; !exists {
		return nil // Already doesn't exist
	}

	delete(creds.Sites, siteHost)

	// Write updated credentials
	globalDir, err := GlobalConfigDir()
	if err != nil {
		return err
	}

	return credfile.UpdateTable(filepath.Join(globalDir, "credentials.toml"), "site", creds.Sites, 0o600)
}

// IsRemoteSite checks if a directory is a remote site clone
func IsRemoteSite(dir string) bool {
	configPath := filepath.Join(dir, ".weg", "site.toml")
	_, err := os.Stat(configPath)
	return err == nil
}
