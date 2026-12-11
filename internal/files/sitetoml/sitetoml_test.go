package sitetoml

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/gavindsouza/weg/internal/errs"
)

func newSample() *Config {
	zone := time.FixedZone("CET", 3600)
	return &Config{
		Site: Site{
			URL:      "https://erp.example.com",
			Name:     "erp",
			ClonedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, zone),
			Auth:     Auth{Method: "api_key"},
			Frappe:   Frappe{Version: "16.0.0"},
			Apps:     map[string]App{"erpnext": {Version: "16.0.0"}},
		},
		Scope: Scope{Modules: []string{"Custom", "Selling"}},
		Modules: map[string]Module{
			"Selling": {App: "erpnext"},
			"_":       {App: "_site"},
		},
		Sync: Sync{
			LastSync: time.Date(2026, 1, 3, 4, 5, 6, 0, zone),
			Entities: Entities{DocType: true, Report: true},
			Exclude:  Exclude{Patterns: []string{"*.pyc"}},
		},
		Versions: map[string]VersionInfo{
			"selling/doctype/quotation/quotation.json": {
				Version:  "2026-01-03 04:05:00",
				Modified: time.Date(2026, 1, 3, 4, 5, 0, 0, zone),
			},
		},
	}
}

func writeSiteTOML(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".weg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".weg", "site.toml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	want := newSample()
	if err := want.Save(dir); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Times come back with a fixed zone of the same offset, so compare them
	// as instants and the rest field by field.
	if !got.Site.ClonedAt.Equal(want.Site.ClonedAt) || !got.Sync.LastSync.Equal(want.Sync.LastSync) {
		t.Errorf("times = %v, %v, want %v, %v",
			got.Site.ClonedAt, got.Sync.LastSync, want.Site.ClonedAt, want.Sync.LastSync)
	}
	for k, v := range want.Versions {
		if !got.Versions[k].Modified.Equal(v.Modified) || got.Versions[k].Version != v.Version {
			t.Errorf("versions[%q] = %+v, want %+v", k, got.Versions[k], v)
		}
	}
	got.Site.ClonedAt, got.Sync.LastSync, got.Versions = want.Site.ClonedAt, want.Sync.LastSync, want.Versions
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip = %+v, want %+v", got, want)
	}
}

func TestSaveMatchesEncoder(t *testing.T) {
	dir := t.TempDir()
	c := newSample()
	if err := c.Save(dir); err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := toml.NewEncoder(&want).Encode(c); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, ".weg", "site.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want.Bytes()) {
		t.Errorf("Save wrote\n%s\nwant\n%s", got, want.Bytes())
	}
	if encoded, encErr := c.Encode(); encErr != nil || !bytes.Equal(encoded, got) {
		t.Errorf("Encode = %q, %v; want the bytes Save wrote", encoded, encErr)
	}
	if !bytes.Contains(got, []byte("cloned_at = 2026-01-02T03:04:05+01:00\n")) {
		t.Errorf("cloned_at is not a TOML datetime:\n%s", got)
	}
	info, err := os.Stat(filepath.Join(dir, ".weg", "site.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Errorf("mode = %o, want 644", info.Mode().Perm())
	}
}

func TestLoadErrors(t *testing.T) {
	dir := t.TempDir()
	_, err := Load(dir)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Load of a missing file = %v, want fs.ErrNotExist", err)
	}
	if code := errs.ToPayload(err).Code; code != errs.CodeConfig {
		t.Errorf("Load of a missing file: code = %q, want %q", code, errs.CodeConfig)
	}
	if err == nil || !strings.HasPrefix(err.Error(), "read .weg/site.toml: ") {
		t.Errorf("Load of a missing file = %v, want the read error text", err)
	}

	writeSiteTOML(t, dir, "[site\n")
	_, err = Load(dir)
	if code := errs.ToPayload(err).Code; code != errs.CodeConfig {
		t.Errorf("Load of garbage: code = %q, want %q", code, errs.CodeConfig)
	}
	if err == nil || !strings.HasPrefix(err.Error(), "parse .weg/site.toml: ") {
		t.Errorf("Load of garbage = %v, want the parse error text", err)
	}
}

func TestLoadRejectsUnknownKeys(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{"top level", "colour = \"red\"\n[site]\nurl = \"u\"\n", "colour"},
		{"in a table", "[site]\nurl = \"u\"\nhost = \"h\"\n", "site.host"},
		{"nested", "[sync.entities]\ndoctype = true\ndoctypes = true\n", "sync.entities.doctypes"},
		{"in a map entry", "[modules.Selling]\napp = \"erpnext\"\nsynced = true\n", "modules.Selling.synced"},
		{"unknown table", "[sync.include]\npatterns = []\n", "sync.include"},
		// The per-module sync flag is gone: [scope] modules replaces it.
		{"dropped module sync", "[modules.Selling]\napp = \"erpnext\"\nsync = false\n", "modules.Selling.sync"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeSiteTOML(t, dir, tt.content)
			c, err := Load(dir)
			if err == nil {
				t.Fatalf("Load = %+v, want an error", c)
			}
			if code := errs.ToPayload(err).Code; code != errs.CodeConfig {
				t.Errorf("code = %q, want %q", code, errs.CodeConfig)
			}
			if !strings.HasPrefix(err.Error(), ".weg/site.toml has unknown keys: ") ||
				!strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to name %q", err, tt.want)
			}
		})
	}

	dir := t.TempDir()
	writeSiteTOML(t, dir, "[site]\nurl = \"u\"\n[versions.\"a/b.json\"]\nversion = \"1\"\n")
	if _, err := Load(dir); err != nil {
		t.Errorf("Load of known keys only = %v", err)
	}
}

// last_sync is where the next pull's window starts, and a site's Version
// times carry microseconds: Encode and Load keep them, so a Version at the
// last window's end is not fetched again nor one just after it skipped.
func TestLastSyncKeepsMicroseconds(t *testing.T) {
	dir := t.TempDir()
	c := newSample()
	c.Sync.LastSync = time.Date(2026, 10, 20, 7, 30, 35, 288949000, time.FixedZone("CEST", 2*3600))
	if err := c.Save(dir); err != nil {
		t.Fatal(err)
	}
	data, err := c.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("last_sync = 2026-10-20T07:30:35.288949+02:00\n")) {
		t.Errorf("last_sync encoded without its microseconds:\n%s", data)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Sync.LastSync.Equal(c.Sync.LastSync) {
		t.Errorf("last_sync loaded as %s, want %s", got.Sync.LastSync, c.Sync.LastSync)
	}
}
