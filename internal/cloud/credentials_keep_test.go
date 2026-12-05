package cloud

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/BurntSushi/toml"
)

func readTOMLMap(t *testing.T, path string) map[string]any {
	t.Helper()
	m := map[string]any{}
	if _, err := toml.DecodeFile(path, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSaveCredentialsKeepsRemoteTables(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	cwd := t.TempDir()
	t.Chdir(cwd)
	creds := &CloudCredentials{Clouds: map[string]*CloudAuth{"frappe": {Token: "a:b"}}}

	globalPath := filepath.Join(xdg, "weg", "credentials.toml")
	localPath := filepath.Join(cwd, ".weg", "credentials.toml")
	for _, p := range []string{globalPath, localPath} {
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(globalPath, []byte("[site.\"erp.example.com\"]\napi_key = \"k\"\n"), 0600)
	os.WriteFile(localPath, []byte("[auth]\napi_key = \"lk\"\n"), 0600)

	if err := SaveCredentials(creds, true); err != nil {
		t.Fatal(err)
	}
	if err := SaveCredentials(creds, false); err != nil {
		t.Fatal(err)
	}

	g := readTOMLMap(t, globalPath)
	if g["site"].(map[string]any)["erp.example.com"].(map[string]any)["api_key"] != "k" {
		t.Errorf("global site table lost: %v", g)
	}
	if g["cloud"].(map[string]any)["frappe"].(map[string]any)["token"] != "a:b" {
		t.Errorf("cloud token missing: %v", g)
	}
	if info, _ := os.Stat(globalPath); info.Mode().Perm() != 0600 {
		t.Errorf("mode = %v", info.Mode().Perm())
	}
	l := readTOMLMap(t, localPath)
	if l["auth"].(map[string]any)["api_key"] != "lk" {
		t.Errorf("local auth table lost: %v", l)
	}
}

func TestLoadScopeReadsOneScope(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	cwd := t.TempDir()
	t.Chdir(cwd)
	os.MkdirAll(filepath.Join(xdg, "weg"), 0755)
	os.MkdirAll(filepath.Join(cwd, ".weg"), 0755)
	os.WriteFile(filepath.Join(xdg, "weg", "credentials.toml"), []byte("[cloud.g]\ntoken = \"g:g\"\n"), 0600)
	os.WriteFile(filepath.Join(cwd, ".weg", "credentials.toml"), []byte("[cloud.l]\ntoken = \"l:l\"\n"), 0600)

	_, creds, err := LoadScope(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(creds.Clouds) != 1 || creds.Clouds["l"] == nil {
		t.Errorf("local scope = %v", creds.Clouds)
	}
}
