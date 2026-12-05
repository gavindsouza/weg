package workspace

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/gavindsouza/weg/internal/remote/export"
)

// The golden files under testdata/init are the bytes the clone's workspace
// setup wrote before Init replaced it, run on the same starting .gitignore.
func readGolden(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "init", name))
	if err != nil {
		t.Fatalf("read golden %s: %v", name, err)
	}
	return string(data)
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func fileMode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return info.Mode().Perm()
}

func TestInit(t *testing.T) {
	tests := []struct {
		name      string
		gitignore *string // nil: no .gitignore before Init
		golden    string  // testdata/init/<golden>.gitignore.golden
		wantMode  fs.FileMode
	}{
		{name: "gitignore absent", golden: "absent", wantMode: 0o644},
		{name: "no final newline", gitignore: ptr("node_modules\n*.pyc"), golden: "no-newline", wantMode: 0o600},
		{name: "final newline", gitignore: ptr("node_modules\n"), golden: "with-newline", wantMode: 0o600},
		{name: "already listed", gitignore: ptr("# mine\nweg_workspace/\n"), golden: "listed", wantMode: 0o600},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			gitignore := filepath.Join(dir, ".gitignore")
			if tt.gitignore != nil {
				if err := os.WriteFile(gitignore, []byte(*tt.gitignore), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			if err := Init(dir); err != nil {
				t.Fatalf("Init() error = %v", err)
			}

			if info, err := os.Stat(filepath.Join(dir, export.WorkspaceDir)); err != nil || !info.IsDir() {
				t.Errorf("workspace directory missing: %v", err)
			}
			if got, want := readFile(t, gitignore), readGolden(t, tt.golden+".gitignore.golden"); got != want {
				t.Errorf(".gitignore = %q, want %q", got, want)
			}
			if got := fileMode(t, gitignore); got != tt.wantMode {
				t.Errorf(".gitignore mode = %v, want %v", got, tt.wantMode)
			}
			preCommit := filepath.Join(dir, ".pre-commit-config.yaml")
			if got, want := readFile(t, preCommit), readGolden(t, "pre-commit-config.yaml.golden"); got != want {
				t.Errorf(".pre-commit-config.yaml = %q, want %q", got, want)
			}
			if got := fileMode(t, preCommit); got != 0o644 {
				t.Errorf(".pre-commit-config.yaml mode = %v, want 0644", got)
			}
		})
	}
}

func TestInitKeepsExistingPreCommitConfig(t *testing.T) {
	dir := t.TempDir()
	preCommit := filepath.Join(dir, ".pre-commit-config.yaml")
	const mine = "repos: []\n"
	if err := os.WriteFile(preCommit, []byte(mine), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := Init(dir); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	if got := readFile(t, preCommit); got != mine {
		t.Errorf(".pre-commit-config.yaml = %q, want it untouched %q", got, mine)
	}
	if got := fileMode(t, preCommit); got != 0o600 {
		t.Errorf(".pre-commit-config.yaml mode = %v, want 0600", got)
	}
}

func TestInitIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	if err := Init(dir); err != nil {
		t.Fatalf("first Init() error = %v", err)
	}
	if err := Init(dir); err != nil {
		t.Fatalf("second Init() error = %v", err)
	}
	if got, want := readFile(t, filepath.Join(dir, ".gitignore")), readGolden(t, "absent.gitignore.golden"); got != want {
		t.Errorf(".gitignore after two runs = %q, want %q", got, want)
	}
}

func TestInitReportsEveryFailedStep(t *testing.T) {
	dir := t.TempDir()
	// A directory where .gitignore should be makes its read fail, while the
	// workspace directory and the pre-commit file are still set up.
	if err := os.Mkdir(filepath.Join(dir, ".gitignore"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := Init(dir); err == nil {
		t.Fatal("Init() error = nil, want the .gitignore failure")
	}
	if info, err := os.Stat(filepath.Join(dir, export.WorkspaceDir)); err != nil || !info.IsDir() {
		t.Errorf("workspace directory missing: %v", err)
	}
	preCommit := readFile(t, filepath.Join(dir, ".pre-commit-config.yaml"))
	if want := readGolden(t, "pre-commit-config.yaml.golden"); preCommit != want {
		t.Errorf(".pre-commit-config.yaml = %q, want %q", preCommit, want)
	}
}

func ptr(s string) *string { return &s }
