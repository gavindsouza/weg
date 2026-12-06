// Package sitetoml reads and writes an export's .weg/site.toml.
//
// site.toml is committed in every export, so the field order and tags below
// fix the bytes Save writes. Change them only together with the golden in
// internal/remote/site.
package sitetoml

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
)

// Config is the content of .weg/site.toml.
type Config struct {
	Site     Site                   `toml:"site"`
	Modules  map[string]Module      `toml:"modules"`
	Sync     Sync                   `toml:"sync"`
	Versions map[string]VersionInfo `toml:"versions"`
}

// Site describes the remote site the export was cloned from.
type Site struct {
	URL      string         `toml:"url"`
	Name     string         `toml:"name"`
	ClonedAt time.Time      `toml:"cloned_at"`
	Auth     Auth           `toml:"auth"`
	Frappe   Frappe         `toml:"frappe"`
	Apps     map[string]App `toml:"apps"`
}

// Auth names the authentication method. The credentials live elsewhere.
type Auth struct {
	Method string `toml:"method"` // "api_key", "password", "oauth"
}

// Frappe holds the site's Frappe version.
type Frappe struct {
	Version string `toml:"version"`
}

// App holds the version of an app installed on the site.
type App struct {
	Version string `toml:"version"`
}

// Module maps a module to the app it is exported into.
type Module struct {
	App  string `toml:"app"`
	Sync bool   `toml:"sync"`
}

// Sync holds the sync settings and the time of the last sync.
type Sync struct {
	LastSync time.Time `toml:"last_sync"`
	Entities Entities  `toml:"entities"`
	Exclude  Exclude   `toml:"exclude"`
}

// Entities turns the sync of each entity type on or off.
type Entities struct {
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

// EntityType names an entity type by its key in [sync.entities].
type EntityType string

// Enabled reports whether the entity type et is synced. An unknown type is
// not.
func (e Entities) Enabled(et EntityType) bool {
	return map[EntityType]bool{
		"doctype":         e.DocType,
		"custom_field":    e.CustomField,
		"property_setter": e.PropertySetter,
		"client_script":   e.ClientScript,
		"server_script":   e.ServerScript,
		"report":          e.Report,
		"print_format":    e.PrintFormat,
		"workflow":        e.Workflow,
		"notification":    e.Notification,
		"letter_head":     e.LetterHead,
		"workspace":       e.Workspace,
		"web_template":    e.WebTemplate,
		"number_card":     e.NumberCard,
		"dashboard":       e.Dashboard,
		"dashboard_chart": e.DashboardChart,
	}[et]
}

// Exclude holds the patterns of paths left out of the sync.
type Exclude struct {
	Patterns []string `toml:"patterns"`
}

// VersionInfo is the sync state of one exported file.
type VersionInfo struct {
	Version  string    `toml:"version"`
	Modified time.Time `toml:"modified"`
}

// name is how messages refer to the file.
const name = ".weg/site.toml"

// path returns the site.toml path of the export at dir.
func path(dir string) string {
	return filepath.Join(dir, ".weg", "site.toml")
}

// Load reads the .weg/site.toml of the export at dir. A key the Config does
// not know fails the load and is named in the error.
func Load(dir string) (*Config, error) {
	data, err := os.ReadFile(path(dir))
	if err != nil {
		return nil, errs.Failure(errs.CodeConfig, "read "+name, err)
	}
	var c Config
	md, err := toml.Decode(string(data), &c)
	if err != nil {
		return nil, errs.Failure(errs.CodeConfig, "parse "+name, err)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, len(undecoded))
		for i, k := range undecoded {
			keys[i] = k.String()
		}
		return nil, errs.Failure(errs.CodeConfig, name+" has unknown keys: "+strings.Join(keys, ", "), nil)
	}
	return &c, nil
}

// Save writes c atomically to the .weg/site.toml of the export at dir,
// creating .weg when it is missing.
func (c *Config) Save(dir string) error {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(c); err != nil {
		return errs.Failure(errs.CodeConfig, "encode "+name, err)
	}
	if err := fsutil.AtomicWrite(path(dir), buf.Bytes(), 0o644); err != nil {
		return errs.Failure(errs.CodeConfig, "write "+name, err)
	}
	return nil
}
