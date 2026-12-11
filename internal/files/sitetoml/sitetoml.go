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
	Scope    Scope                  `toml:"scope"`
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

// Scope names the modules the export fetches and exports. None means
// every module.
type Scope struct {
	Modules []string `toml:"modules"`
}

// Module maps a module to the app it is exported into.
type Module struct {
	App string `toml:"app"`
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
	FlowAgent      bool `toml:"flow_agent"`
	FlowTool       bool `toml:"flow_tool"`
	FlowTrigger    bool `toml:"flow_trigger"`
	FlowSkill      bool `toml:"flow_skill"`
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
	return Decode(data)
}

// Decode parses the bytes of a .weg/site.toml, such as one committed at an
// earlier commit, as Load does.
func Decode(data []byte) (*Config, error) {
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

// Encode returns the bytes Save writes for c.
func (c *Config) Encode() ([]byte, error) {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(c); err != nil {
		return nil, errs.Failure(errs.CodeConfig, "encode "+name, err)
	}
	return buf.Bytes(), nil
}

// Save writes c atomically to the .weg/site.toml of the export at dir,
// creating .weg when it is missing.
func (c *Config) Save(dir string) error {
	data, err := c.Encode()
	if err != nil {
		return err
	}
	if err := fsutil.AtomicWrite(path(dir), data, 0o644); err != nil {
		return errs.Failure(errs.CodeConfig, "write "+name, err)
	}
	return nil
}
