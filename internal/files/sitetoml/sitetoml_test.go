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

	"github.com/BurntSushi/toml"
)

type module struct {
	Doctypes []string `toml:"doctypes"`
}

type sample struct {
	Site struct {
		URL  string `toml:"url"`
		Name string `toml:"name"`
	} `toml:"site"`
	Modules map[string]module `toml:"modules"`
}

func newSample() sample {
	var s sample
	s.Site.URL = "https://erp.example.com"
	s.Site.Name = "erp"
	s.Modules = map[string]module{
		"Selling": {Doctypes: []string{"Quotation", "Sales Order"}},
		"Stock":   {Doctypes: []string{}},
	}
	return s
}

func TestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	want := newSample()
	if err := Save(dir, want); err != nil {
		t.Fatal(err)
	}
	var got sample
	if err := Load(dir, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip = %+v, want %+v", got, want)
	}
}

func TestSaveMatchesEncoder(t *testing.T) {
	dir := t.TempDir()
	s := newSample()
	if err := Save(dir, &s); err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := toml.NewEncoder(&want).Encode(&s); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, ".weg", "site.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want.Bytes()) {
		t.Errorf("Save wrote\n%s\nwant\n%s", got, want.Bytes())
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
	var s sample
	err := Load(dir, &s)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Load of a missing file = %v, want fs.ErrNotExist", err)
	}
	if err == nil || !strings.HasPrefix(err.Error(), "failed to read site config: ") {
		t.Errorf("Load of a missing file = %v, want the read error text", err)
	}

	if err = os.MkdirAll(filepath.Join(dir, ".weg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, ".weg", "site.toml"), []byte("[site\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err = Load(dir, &s)
	if err == nil || !strings.HasPrefix(err.Error(), "failed to parse site config: ") {
		t.Errorf("Load of garbage = %v, want the parse error text", err)
	}
}
