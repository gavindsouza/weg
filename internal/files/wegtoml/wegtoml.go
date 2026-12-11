// Package wegtoml reads weg's project configuration into one typed Config.
//
// The same schema lives in two files: weg.toml in a bench layout, where the
// tables sit at the top level, and pyproject.toml in an app layout, where
// they sit under [tool.weg]. Decode accepts both and reports every key
// outside the schema, so a typo is an error rather than a silent default.
package wegtoml

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/gavindsouza/weg/internal/errs"
)

// pyprojectFile is the base name of a pyproject, whose tables for weg sit
// under [tool.weg].
const pyprojectFile = "pyproject.toml"

// Config is the content of weg.toml, or of [tool.weg] in a pyproject.toml.
type Config struct {
	Frappe   FrappeSettings         `toml:"frappe"`
	Apps     map[string]AppSettings `toml:"apps"`
	Sites    []SiteConfig           `toml:"sites"`
	Services ServicesConfig         `toml:"services"`

	// project is the app layout's own app, read from pyproject.toml; see
	// ProjectApp.
	project string
}

// ProjectApp returns the project's own app in an app layout: the [project]
// name of the pyproject.toml that holds [tool.weg], as a module, in lower
// case with "-" as "_" ("My-App" is my_app). A site may name it without an
// [apps] table for it. It is empty for weg.toml and for a pyproject.toml
// without [tool.weg] or without a name.
func (c Config) ProjectApp() string {
	return c.project
}

// FrappeSettings contains Frappe framework configuration.
type FrappeSettings struct {
	Version  string `toml:"version"`  // e.g., "15" or "version-15"
	Database string `toml:"database"` // mariadb, postgres, sqlite
}

// AppSettings represents configuration for a single app.
type AppSettings struct {
	URL      string `toml:"url,omitempty"`
	Branch   string `toml:"branch,omitempty"`
	Path     string `toml:"path,omitempty"` // For local development
	Excluded bool   `toml:"excluded,omitempty"`
}

// SiteConfig represents a site configuration.
type SiteConfig struct {
	Name        string   `toml:"name"`
	Apps        []string `toml:"apps,omitempty"` // Apps to install on site
	AdminPass   string   `toml:"admin_password,omitempty"`
	DefaultSite bool     `toml:"default,omitempty"`
	Domains     []string `toml:"domains,omitempty"`
	// Config is merged into the site's site_config.json after new-site and
	// before the apps are installed.
	Config map[string]any `toml:"config,omitempty"`
}

// ServicesConfig contains service configuration overrides.
type ServicesConfig struct {
	Redis    RedisConfig    `toml:"redis,omitempty"`
	Database DatabaseConfig `toml:"database,omitempty"`
	Web      WebConfig      `toml:"web,omitempty"`
	Workers  map[string]int `toml:"workers,omitempty"` // Queue name -> instance count
}

// RedisConfig contains Redis service configuration.
type RedisConfig struct {
	CachePort int `toml:"cache_port,omitempty"`
	QueuePort int `toml:"queue_port,omitempty"`
}

// DatabaseConfig contains database service configuration.
type DatabaseConfig struct {
	Host     string `toml:"host,omitempty"`
	Port     int    `toml:"port,omitempty"`
	RootPass string `toml:"root_password,omitempty"`
	Version  string `toml:"version,omitempty"` // MariaDB version, e.g. "10.6"
}

// WebConfig contains web server configuration.
type WebConfig struct {
	Port          int   `toml:"port,omitempty"`
	SocketPort    int   `toml:"socket_port,omitempty"`
	DeveloperMode *bool `toml:"developer_mode,omitempty"` // nil = default (true), explicit false = disabled
}

type pyproject struct {
	Project struct {
		Name string `toml:"name"`
	} `toml:"project"`
	Tool struct {
		Weg Config `toml:"weg"`
	} `toml:"tool"`
}

// Decode parses src as the file name, which is weg.toml or pyproject.toml
// by its base. It reports keys the schema does not know and does not
// validate values; see Validate.
func Decode(name string, src []byte) (Config, error) {
	file := filepath.Base(name)
	var (
		cfg    Config
		md     toml.MetaData
		err    error
		pyp    pyproject
		prefix string
	)
	if file == pyprojectFile {
		md, err = toml.NewDecoder(bytes.NewReader(src)).Decode(&pyp)
		cfg = pyp.Tool.Weg
		prefix = "tool.weg"
	} else {
		md, err = toml.NewDecoder(bytes.NewReader(src)).Decode(&cfg)
	}
	if err != nil {
		return Config{}, parseError(file, err)
	}
	if prefix != "" && md.IsDefined("tool", "weg") {
		cfg.project = strings.ReplaceAll(strings.ToLower(pyp.Project.Name), "-", "_")
	}
	for _, key := range md.Undecoded() {
		dotted := key.String()
		if prefix != "" && dotted != prefix && !strings.HasPrefix(dotted, prefix+".") {
			continue
		}
		if legacyKey(dotted, prefix) {
			continue
		}
		return Config{}, errs.Usage(errs.CodeConfig, fmt.Sprintf("%s: unknown key %s", file, dotted))
	}
	return cfg, nil
}

// legacyKey reports whether dotted, a key outside the schema, belongs to the
// [bench] table that weg init, weg convert and the new-app template write.
// It is the one rule for that table: every reader that decodes the whole
// file skips these keys, in weg.toml at the top level and in a pyproject
// under prefix. Keys such as benchx are not covered.
func legacyKey(dotted, prefix string) bool {
	table := "bench"
	if prefix != "" {
		table = prefix + "." + table
	}
	return dotted == table || strings.HasPrefix(dotted, table+".")
}

func parseError(file string, err error) error {
	var perr toml.ParseError
	if errors.As(err, &perr) {
		return errs.Usage(errs.CodeConfig, fmt.Sprintf("%s: line %d, column %d: %s",
			file, perr.Position.Line, perr.Position.Col, perr.Message))
	}
	return errs.Usage(errs.CodeConfig, fmt.Sprintf("%s: %v", file, err))
}

// Load reads the file at path, decodes it by its base name and validates it.
func Load(path string) (Config, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return Config{}, errs.Failure(errs.CodeConfig, "read "+filepath.Base(path), err)
	}
	cfg, err := Decode(path, src)
	if err != nil {
		return Config{}, err
	}
	if err := Validate(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// LoadSites reads only the [[sites]] entries of the file at path. Unlike Load
// it ignores every other table, so a weg.toml that still carries the legacy
// [bench] table, which weg init and weg convert write, can still name its
// sites. Unknown keys inside an entry are still errors. The [bench] rule
// itself lives in legacyKey.
func LoadSites(path string) ([]SiteConfig, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, errs.Failure(errs.CodeConfig, "read "+filepath.Base(path), err)
	}
	file := filepath.Base(path)
	var (
		sites struct {
			Sites []SiteConfig `toml:"sites"`
		}
		pyp struct {
			Tool struct {
				Weg struct {
					Sites []SiteConfig `toml:"sites"`
				} `toml:"weg"`
			} `toml:"tool"`
		}
		md     toml.MetaData
		prefix = "sites"
	)
	if file == pyprojectFile {
		md, err = toml.NewDecoder(bytes.NewReader(src)).Decode(&pyp)
		sites.Sites = pyp.Tool.Weg.Sites
		prefix = "tool.weg.sites"
	} else {
		md, err = toml.NewDecoder(bytes.NewReader(src)).Decode(&sites)
	}
	if err != nil {
		return nil, parseError(file, err)
	}
	for _, key := range md.Undecoded() {
		if dotted := key.String(); strings.HasPrefix(dotted, prefix+".") {
			return nil, errs.Usage(errs.CodeConfig, fmt.Sprintf("%s: unknown key %s", file, dotted))
		}
	}
	return sites.Sites, nil
}

// AppOrder returns the names under [apps] in the order the file at path
// lists them. Config.Apps is a map, so this is the one place that order
// survives; apps.txt and the install order follow it. It checks no values.
func AppOrder(path string) ([]string, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, errs.Failure(errs.CodeConfig, "read "+filepath.Base(path), err)
	}
	file := filepath.Base(path)
	prefix := []string{"apps"}
	if file == pyprojectFile {
		prefix = []string{"tool", "weg", "apps"}
	}
	var doc map[string]any
	md, err := toml.NewDecoder(bytes.NewReader(src)).Decode(&doc)
	if err != nil {
		return nil, parseError(file, err)
	}
	// An app written with dotted keys (erpnext.url = ...) has no key of
	// its own, only its fields', so every key below the prefix names one.
	var names []string
	for _, key := range md.Keys() {
		if len(key) > len(prefix) && slices.Equal(key[:len(prefix)], prefix) && !slices.Contains(names, key[len(prefix)]) {
			names = append(names, key[len(prefix)])
		}
	}
	return names, nil
}

// Encode renders cfg as a fresh weg.toml. It does not keep comments; edits to
// an existing file belong to the config editor.
func Encode(cfg Config) ([]byte, error) {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(cfg); err != nil {
		return nil, errs.Failure(errs.CodeConfig, "encode weg.toml", err)
	}
	return buf.Bytes(), nil
}
