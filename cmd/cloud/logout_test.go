package cloud

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestLogoutWritesOnlyItsScope(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	cwd := t.TempDir()
	t.Chdir(cwd)
	gdir := filepath.Join(xdg, "weg")
	ldir := filepath.Join(cwd, ".weg")
	os.MkdirAll(gdir, 0755)
	os.MkdirAll(ldir, 0755)
	os.WriteFile(filepath.Join(gdir, "credentials.toml"), []byte("[cloud.frappe]\ntoken = \"g:g\"\n[site.x]\napi_key = \"k\"\n"), 0600)
	os.WriteFile(filepath.Join(gdir, "config.toml"), []byte("default = \"frappe\"\n"), 0644)
	lp := filepath.Join(ldir, "credentials.toml")
	os.WriteFile(lp, []byte("[cloud.mine]\ntoken = \"l:l\"\n"), 0600)

	oldG, oldA := logoutGlobal, logoutAll
	logoutGlobal, logoutAll = false, false
	t.Cleanup(func() { logoutGlobal, logoutAll = oldG, oldA })

	if err := runLogout(nil, []string{"mine"}); err != nil {
		t.Fatal(err)
	}
	l := map[string]any{}
	toml.DecodeFile(lp, &l)
	if c, _ := l["cloud"].(map[string]any); len(c) != 0 {
		t.Errorf("local file should have no cloud entries: %v", l)
	}

	logoutAll = true
	if err := removeAllCredentials(true); err != nil {
		t.Fatal(err)
	}
	g := map[string]any{}
	if _, err := toml.DecodeFile(filepath.Join(gdir, "credentials.toml"), &g); err != nil {
		t.Fatalf("global credentials file gone: %v", err)
	}
	if g["site"].(map[string]any)["x"] == nil || g["cloud"] != nil {
		t.Errorf("logout --all should drop only cloud: %v", g)
	}
}
