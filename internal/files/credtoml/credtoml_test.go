package credtoml

import (
	"os"
	"path/filepath"
	"testing"
)

func decodeFile(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	if err := Decode(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

type auth struct {
	APIKey    string `toml:"api_key"`
	APISecret string `toml:"api_secret"`
}

func TestUpdateTableKeepsOtherTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.toml")
	if err := os.WriteFile(path, []byte("[cloud.frappe]\ntoken = \"a:b\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UpdateTable(path, "auth", auth{APIKey: "k", APISecret: "s"}, 0o600); err != nil {
		t.Fatal(err)
	}
	m := decodeFile(t, path)
	cloud, _ := m["cloud"].(map[string]any)
	frappe, _ := cloud["frappe"].(map[string]any)
	if frappe["token"] != "a:b" {
		t.Errorf("cloud table lost: %v", m)
	}
	a, _ := m["auth"].(map[string]any)
	if a["api_key"] != "k" || a["api_secret"] != "s" {
		t.Errorf("auth table = %v, want k/s", m["auth"])
	}
}

func TestUpdateTableKeepsExistingMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.toml")
	if err := os.WriteFile(path, []byte("x = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UpdateTable(path, "auth", auth{APIKey: "k"}, 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %o, want 600", info.Mode().Perm())
	}
}

func TestUpdateTableNewFileGetsPerm(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "credentials.toml")
	if err := UpdateTable(path, "auth", auth{APIKey: "k"}, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %o, want 600", info.Mode().Perm())
	}
}

func TestUpdateTableNilRemovesKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.toml")
	if err := os.WriteFile(path, []byte("keep = 1\n\n[auth]\napi_key = \"k\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UpdateTable(path, "auth", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m := decodeFile(t, path)
	if _, ok := m["auth"]; ok {
		t.Errorf("auth survived a nil update: %v", m)
	}
	if m["keep"] != int64(1) {
		t.Errorf("keep = %v, want 1", m["keep"])
	}
}

func TestUpdateTableRefusesGarbage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.toml")
	garbage := []byte("[auth\nthis is not toml")
	if err := os.WriteFile(path, garbage, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UpdateTable(path, "auth", auth{APIKey: "k"}, 0o600); err == nil {
		t.Fatal("expected an error updating an unparsable file")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(garbage) {
		t.Errorf("file changed to %q", got)
	}
}

func TestDecodeRejectsGarbage(t *testing.T) {
	var m map[string]any
	if err := Decode([]byte("[auth"), &m); err == nil {
		t.Fatal("expected an error decoding garbage")
	}
}
