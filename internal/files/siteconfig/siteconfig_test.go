package siteconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMergeKeepsKeysAndMode(t *testing.T) {
	p := filepath.Join(t.TempDir(), "site_config.json")
	orig := `{"db_password": "s3", "big": 12345678901234567890, "keep": [1]}`
	if err := os.WriteFile(p, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	changed, err := Merge(p, map[string]any{"db_name": "x", "port": 8000})
	if err != nil || !changed {
		t.Fatalf("Merge = %v, %v", changed, err)
	}
	data, _ := os.ReadFile(p)
	wants := []string{`"db_password": "s3"`, "12345678901234567890", `"keep"`, `"db_name": "x"`, `"port": 8000`}
	for _, want := range wants {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %s in\n%s", want, data)
		}
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", st.Mode().Perm())
	}
	cfg, err := Read(p)
	if err != nil || cfg["db_name"] != "x" {
		t.Errorf("Read = %v, %v", cfg, err)
	}
}

func TestMergeNoChangeNoWrite(t *testing.T) {
	p := filepath.Join(t.TempDir(), "common_site_config.json")
	if changed, err := Merge(p, map[string]any{"a": 1}); err != nil || !changed {
		t.Fatalf("create = %v, %v", changed, err)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o644 {
		t.Errorf("new file mode = %v", st.Mode().Perm())
	}
	before, _ := os.Stat(p)
	changed, err := Merge(p, map[string]any{"a": 1})
	if err != nil || changed {
		t.Fatalf("second Merge = %v, %v; want unchanged", changed, err)
	}
	after, _ := os.Stat(p)
	if !os.SameFile(before, after) {
		t.Error("file was replaced although nothing differed")
	}
	if changed, _ := Merge(p, map[string]any{"a": 2}); !changed {
		t.Error("changed value not written")
	}
}

func TestMergeRefusesGarbage(t *testing.T) {
	p := filepath.Join(t.TempDir(), "site_config.json")
	if err := os.WriteFile(p, []byte(`{not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Merge(p, map[string]any{"a": 1}); err == nil {
		t.Fatal("garbage accepted")
	}
	if data, _ := os.ReadFile(p); string(data) != `{not json` {
		t.Errorf("garbage clobbered: %s", data)
	}
	if _, err := Read(p); err == nil {
		t.Error("Read accepted garbage")
	}
}

func TestReadMissingAndBlank(t *testing.T) {
	d := t.TempDir()
	if cfg, err := Read(filepath.Join(d, "none.json")); err != nil || len(cfg) != 0 {
		t.Errorf("missing = %v, %v", cfg, err)
	}
	p := filepath.Join(d, "blank.json")
	if err := os.WriteFile(p, []byte("\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if cfg, err := Read(p); err != nil || len(cfg) != 0 {
		t.Errorf("blank = %v, %v", cfg, err)
	}
}

func TestCopy(t *testing.T) {
	d := t.TempDir()
	src := filepath.Join(d, "a.json")
	if err := os.WriteFile(src, []byte(`{"x":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(d, "backups", "site", "a.json")
	if err := Copy(src, dst); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(dst)
	st, _ := os.Stat(dst)
	if string(data) != `{"x":1}` || st.Mode().Perm() != 0o600 {
		t.Errorf("copy = %q mode %v", data, st.Mode().Perm())
	}
	if err := Copy(filepath.Join(d, "none"), dst); err == nil {
		t.Error("missing source copied")
	}
}
