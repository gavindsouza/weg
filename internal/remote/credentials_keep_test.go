package remote

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/BurntSushi/toml"
)

func decodeMap(t *testing.T, path string) map[string]any {
	t.Helper()
	m := map[string]any{}
	if _, err := toml.DecodeFile(path, &m); err != nil {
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
	os.MkdirAll(filepath.Dir(gp), 0755)
	os.WriteFile(gp, []byte("[cloud.frappe]\ntoken = \"a:b\"\n"), 0600)

	if err := SaveGlobalCredentials("erp.example.com", &CredentialAuth{APIKey: "k", APISecret: "s"}); err != nil {
		t.Fatal(err)
	}
	m := decodeMap(t, gp)
	if cloudToken(m) != "a:b" {
		t.Errorf("cloud token lost after save: %v", m)
	}
	if m["site"].(map[string]any)["erp.example.com"].(map[string]any)["api_key"] != "k" {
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
	os.MkdirAll(filepath.Dir(lp), 0755)
	os.WriteFile(lp, []byte("[cloud.frappe]\ntoken = \"a:b\"\n"), 0600)
	if err := (&Credentials{Auth: CredentialAuth{APIKey: "lk", APISecret: "ls"}}).Save(dir); err != nil {
		t.Fatal(err)
	}
	m = decodeMap(t, lp)
	if cloudToken(m) != "a:b" || m["auth"].(map[string]any)["api_key"] != "lk" {
		t.Errorf("local save lost a table: %v", m)
	}
}
