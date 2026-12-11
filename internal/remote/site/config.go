/*
Copyright © 2025 Gavin <me@gavv.in>

Remote site configuration handling.
Manages .weg/site.toml.
*/

package site

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gavindsouza/weg/internal/files/sitetoml"
)

// The site.toml types live in internal/files/sitetoml; these names keep
// the engine's callers unchanged.
type (
	// SiteConfig is the content of .weg/site.toml.
	SiteConfig = sitetoml.Config
	// SiteInfo describes the remote site the export was cloned from.
	SiteInfo = sitetoml.Site
	// AuthInfo names the authentication method.
	AuthInfo = sitetoml.Auth
	// FrappeInfo holds the site's Frappe version.
	FrappeInfo = sitetoml.Frappe
	// AppInfo holds the version of an installed app.
	AppInfo = sitetoml.App
	// ModuleInfo maps a module to the app it is exported into.
	ModuleInfo = sitetoml.Module
	// SyncSettings holds the sync settings and the last sync time.
	SyncSettings = sitetoml.Sync
	// EntitySyncSettings turns the sync of each entity type on or off.
	EntitySyncSettings = sitetoml.Entities
	// ExcludeSettings holds the patterns left out of the sync.
	ExcludeSettings = sitetoml.Exclude
	// VersionInfo is the sync state of one exported file.
	VersionInfo = sitetoml.VersionInfo
)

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
		// An empty scope is every module.
		Scope: sitetoml.Scope{Modules: []string{}},
		Modules: map[string]ModuleInfo{
			"Custom": {App: "_site"},
			"_":      {App: "_site"}, // Catch-all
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
				// A site without Flow skips these types without a message.
				FlowAgent:   true,
				FlowTool:    true,
				FlowTrigger: true,
				FlowSkill:   true,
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
	return sitetoml.Load(dir)
}

// DecodeSiteConfig parses the bytes of a .weg/site.toml, such as one
// committed at the site branch's start.
func DecodeSiteConfig(data []byte) (*SiteConfig, error) {
	return sitetoml.Decode(data)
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

// IsRemoteSite checks if a directory is a remote site clone
func IsRemoteSite(dir string) bool {
	configPath := filepath.Join(dir, ".weg", "site.toml")
	_, err := os.Stat(configPath)
	return err == nil
}
