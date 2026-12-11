package frappe

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/run"
)

// benchToml is a bench layout's weg.toml with one site.
const benchToml = `[frappe]
version = "15"

[[sites]]
name = "site1"
`

// hostInterpreter returns the dev shell's python3. The helper tests need a real
// interpreter, so its absence fails them unless -short is given.
func hostInterpreter(t *testing.T) string {
	t.Helper()
	path, err := run.LookPath("python3")
	if err != nil {
		if testing.Short() {
			t.Skip("python3 not on PATH")
		}
		t.Fatalf("python3 not on PATH: run the tests in the dev shell (nix develop -c go test): %v", err)
	}
	return path
}

// writeFile writes a fixture file, creating its directories.
func writeFile(t *testing.T, path, content string, perm os.FileMode) {
	t.Helper()
	if err := fsutil.AtomicWriteString(path, content, perm); err != nil {
		t.Fatal(err)
	}
}

// physicalTempDir returns a fresh temporary directory with its symlinks
// resolved, as project.Find reports paths.
func physicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// helperFixture is a bench whose env/bin/python is a shell script, with
// the stub frappe package on PYTHONPATH.
type helperFixture struct {
	dir    string
	stdout *bytes.Buffer
	stderr *bytes.Buffer
	client *Client
}

// newHelperFixture builds a bench at a temp dir. launcher is the body of
// env/bin/python; "" execs the dev shell's python3.
func newHelperFixture(t *testing.T, launcher string) *helperFixture {
	t.Helper()
	real := hostInterpreter(t)
	if launcher == "" {
		launcher = "exec '" + real + "' \"$@\"\n"
	}
	dir := physicalTempDir(t)
	writeFile(t, filepath.Join(dir, "weg.toml"), benchToml, 0o644)
	writeFile(t, filepath.Join(dir, "sites", "site1", "site_config.json"), "{}\n", 0o644)
	interpreter := filepath.Join(dir, "env", "bin", "python")
	writeFile(t, interpreter, "#!/bin/sh\n"+launcher, 0o755)
	stub, err := filepath.Abs(filepath.Join("helper", "tests", "stub"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PYTHONPATH", stub)
	t.Setenv("PYTHONDONTWRITEBYTECODE", "1")
	t.Setenv("WEG_STUB_LOG", filepath.Join(dir, "stub-log.jsonl"))
	f := &helperFixture{dir: dir, stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	f.client = &Client{
		Bench:    Bench{Dir: dir},
		Site:     "site1",
		Runner:   run.Exec{},
		CacheDir: t.TempDir(),
		Stdout:   f.stdout,
		Stderr:   f.stderr,
	}
	return f
}

// stubEvents returns the stub frappe's event names in order.
func (f *helperFixture) stubEvents(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, "stub-log.jsonl"))
	if err != nil {
		return ""
	}
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		_, rest, _ := strings.Cut(line, `"event": "`)
		name, _, _ := strings.Cut(rest, `"`)
		names = append(names, name)
	}
	return strings.Join(names, " ")
}
