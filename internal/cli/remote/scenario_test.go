package remote

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/remote/site/sitetest"
)

// gitEnv gives git a fixed identity and no user or system config.
func gitEnv(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME": "Test", "GIT_AUTHOR_EMAIL": "test@example.com",
		"GIT_COMMITTER_NAME": "Test", "GIT_COMMITTER_EMAIL": "test@example.com",
	} {
		t.Setenv(k, v)
	}
}

// excludeAllBut is the --exclude list of every shipped type but keep.
func excludeAllBut(keep site.EntityType) string {
	var out []string
	for _, def := range site.Entities() {
		if def.Shipped && def.Type != keep {
			out = append(out, string(def.Type))
		}
	}
	return strings.Join(out, ",")
}

// A clone and then a pull through the commands: the clone writes the
// site's Server Script, a change made on the site reaches the file through
// the pull, stdout carries nothing and the progress is on stderr.
func TestCloneThenPullThroughTheCommands(t *testing.T) {
	gitEnv(t)
	s := sitetest.New(t)
	s.Seed("Server Script", "calc", map[string]any{
		"module": "Projects", "script_type": "API", "api_method": "calc", "script": "x = 2",
	})
	dir := filepath.Join(t.TempDir(), "acme")
	code := filepath.Join(dir, "projects", "server_script", "calc.py")

	f, out, errOut := testFactory(os.Getenv)
	err := execute(t, NewCmdRemote(f), "clone", s.URL(), dir,
		"--api-key=key", "--api-secret=secret", "--non-interactive",
		"--exclude="+excludeAllBut(site.EntityServerScript))
	if err != nil {
		t.Fatalf("clone: %v\nstderr:\n%s", err, errOut)
	}
	if out.Len() != 0 {
		t.Errorf("clone stdout = %q, want nothing", out.String())
	}
	for _, want := range []string{"Connected", "Initializing git repository..."} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("clone stderr = %q, want %q", errOut.String(), want)
		}
	}
	if got := readFile(t, code); strings.TrimSpace(got) != "x = 2" {
		t.Fatalf("calc.py after the clone = %q, want the site's script", got)
	}

	s.Set("Server Script", "calc", "script", "x = 3")
	t.Chdir(dir)
	f, out, errOut = testFactory(os.Getenv)
	if err := execute(t, NewCmdRemote(f), "pull"); err != nil {
		t.Fatalf("pull: %v\nstderr:\n%s", err, errOut)
	}
	if out.Len() != 0 {
		t.Errorf("pull stdout = %q, want nothing", out.String())
	}
	for _, want := range []string{"Connected", "Fetching customizations..."} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("pull stderr = %q, want %q", errOut.String(), want)
		}
	}
	if got := readFile(t, code); strings.TrimSpace(got) != "x = 3" {
		t.Errorf("calc.py after the pull = %q, want the site's change", got)
	}
}

// A dry-run pull writes its plan to stdout and changes nothing.
func TestPullDryRunWritesThePlanToStdout(t *testing.T) {
	gitEnv(t)
	s := sitetest.New(t)
	s.Seed("Server Script", "calc", map[string]any{
		"module": "Projects", "script_type": "API", "api_method": "calc", "script": "x = 2",
	})
	dir := filepath.Join(t.TempDir(), "acme")
	f, _, errOut := testFactory(os.Getenv)
	if err := execute(t, NewCmdClone(f, nil), s.URL(), dir, "--api-key=key", "--api-secret=secret",
		"--non-interactive", "--exclude="+excludeAllBut(site.EntityServerScript)); err != nil {
		t.Fatalf("clone: %v\nstderr:\n%s", err, errOut)
	}
	s.Set("Server Script", "calc", "script", "x = 3")
	t.Chdir(dir)
	f, out, errOut := testFactory(os.Getenv)
	if err := execute(t, NewCmdPull(f, nil), "--dry-run"); err != nil {
		t.Fatalf("pull --dry-run: %v\nstderr:\n%s", err, errOut)
	}
	if got, want := out.String(), "\nDry run - would update 1 entities:\n  server_script: calc\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if got := readFile(t, filepath.Join(dir, "projects", "server_script", "calc.py")); strings.TrimSpace(got) != "x = 2" {
		t.Errorf("calc.py after a dry run = %q, want it unchanged", got)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
