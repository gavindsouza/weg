package site

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gavindsouza/weg/internal/files/credtoml"
	"github.com/gavindsouza/weg/internal/fsutil"
)

func decodeMap(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	if err := credtoml.Decode(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func cloudToken(m map[string]any) any {
	c, _ := m["cloud"].(map[string]any)
	f, _ := c["frappe"].(map[string]any)
	return f["token"]
}

func TestCredentialSavesKeepCloudTokens(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	gp := filepath.Join(xdg, "weg", "credentials.toml")
	if err := fsutil.AtomicWrite(gp, []byte("[cloud.frappe]\ntoken = \"a:b\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := SaveGlobalCredentials("erp.example.com", &CredentialAuth{APIKey: "k", APISecret: "s"}); err != nil {
		t.Fatal(err)
	}
	m := decodeMap(t, gp)
	if cloudToken(m) != "a:b" {
		t.Errorf("cloud token lost after save: %v", m)
	}
	sites, _ := m["site"].(map[string]any)
	entry, _ := sites["erp.example.com"].(map[string]any)
	if entry["api_key"] != "k" {
		t.Errorf("site entry missing: %v", m)
	}

	if err := RemoveGlobalCredentials("erp.example.com"); err != nil {
		t.Fatal(err)
	}
	m = decodeMap(t, gp)
	if cloudToken(m) != "a:b" {
		t.Errorf("cloud token lost after remove: %v", m)
	}
	if s, _ := m["site"].(map[string]any); s["erp.example.com"] != nil {
		t.Errorf("site entry not removed: %v", m)
	}

	dir := t.TempDir()
	lp := filepath.Join(dir, ".weg", "credentials.toml")
	if err := fsutil.AtomicWrite(lp, []byte("[cloud.frappe]\ntoken = \"a:b\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (&Credentials{Auth: CredentialAuth{APIKey: "lk", APISecret: "ls"}}).Save(dir); err != nil {
		t.Fatal(err)
	}
	m = decodeMap(t, lp)
	auth, _ := m["auth"].(map[string]any)
	if cloudToken(m) != "a:b" || auth["api_key"] != "lk" {
		t.Errorf("local save lost a table: %v", m)
	}
}
