package devbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMissingFile(t *testing.T) {
	f, err := Load(filepath.Join(t.TempDir(), "devbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	if f.Exists() {
		t.Error("missing file reports exists")
	}
	b, err := f.Bytes()
	if err != nil || string(b) != "{}\n" {
		t.Errorf("Bytes = %q, %v", b, err)
	}
}

func TestMergeKeepsUnknownKeysAndMode(t *testing.T) {
	p := filepath.Join(t.TempDir(), "devbox.json")
	orig := `{"$schema": "x", "shell": {"init_hook": ["echo hi"]},
		"packages": {"python": "3.11", "git": "latest"}, "env": {"A": "1"}}`
	if err := os.WriteFile(p, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Exists() {
		t.Error("existing file reports missing")
	}
	if err := f.SetPackages(map[string]string{"python": "3.14", "nodejs": "24"}); err != nil {
		t.Fatal(err)
	}
	if err := f.SetEnv(map[string]string{"B": "2"}); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(p); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(p)
	s := string(data)
	wants := []string{
		`"$schema": "x"`, `"init_hook"`, `"python": "3.14"`, `"git": "latest"`,
		`"nodejs": "24"`, `"A": "1"`, `"B": "2"`,
	}
	for _, want := range wants {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in\n%s", want, s)
		}
	}
	if !strings.HasSuffix(s, "}\n") {
		t.Error("no trailing newline")
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", st.Mode().Perm())
	}
	if !f.Equal(data) {
		t.Error("Equal false for the saved bytes")
	}
	if f.Equal([]byte("{}")) {
		t.Error("Equal true for different bytes")
	}
}

func TestListPackagesConverted(t *testing.T) {
	p := filepath.Join(t.TempDir(), "devbox.json")
	if err := os.WriteFile(p, []byte(`{"packages": ["python@3.11", "git"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.SetPackages(nil); err != nil {
		t.Fatal(err)
	}
	b, _ := f.Bytes()
	if !strings.Contains(string(b), `"python": "3.11"`) || !strings.Contains(string(b), `"git": "latest"`) {
		t.Errorf("list not converted:\n%s", b)
	}
}

func TestBadInput(t *testing.T) {
	p := filepath.Join(t.TempDir(), "devbox.json")
	if err := os.WriteFile(p, []byte(`{`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil {
		t.Error("garbage accepted")
	}
	if err := os.WriteFile(p, []byte(`{"packages": 3, "env": []}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if f.SetPackages(nil) == nil || f.SetEnv(nil) == nil {
		t.Error("wrong shapes accepted")
	}
}
