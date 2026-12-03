package services

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func TestNewManager(t *testing.T) {
	m := NewManager("/test/bench")

	if m.BenchPath != "/test/bench" {
		t.Errorf("BenchPath = %q, want /test/bench", m.BenchPath)
	}
	if m.Verbose {
		t.Error("Verbose should be false by default")
	}
	if m.ProcessComposePort != 0 {
		t.Errorf("ProcessComposePort = %d, want 0", m.ProcessComposePort)
	}
	if m.RunID != "" {
		t.Errorf("RunID = %q, want empty", m.RunID)
	}
}

func TestIsDevboxProject(t *testing.T) {
	t.Run("with devbox.json", func(t *testing.T) {
		tmpDir := t.TempDir()
		m := NewManager(tmpDir)

		// Create devbox.json
		devboxPath := filepath.Join(tmpDir, "devbox.json")
		if err := os.WriteFile(devboxPath, []byte("{}"), 0644); err != nil {
			t.Fatalf("Failed to create devbox.json: %v", err)
		}

		if !m.isDevboxProject() {
			t.Error("isDevboxProject should return true when devbox.json exists")
		}
	})

	t.Run("without devbox.json", func(t *testing.T) {
		tmpDir := t.TempDir()
		m := NewManager(tmpDir)

		if m.isDevboxProject() {
			t.Error("isDevboxProject should return false when devbox.json doesn't exist")
		}
	})
}

func TestContainsNullDelimited(t *testing.T) {
	tests := []struct {
		name    string
		data    []byte
		pattern string
		want    bool
	}{
		{
			name:    "single matching var",
			data:    []byte("WEG_RUNNER=abc123\x00"),
			pattern: "WEG_RUNNER=abc123",
			want:    true,
		},
		{
			name:    "matching var among multiple",
			data:    []byte("PATH=/usr/bin\x00WEG_RUNNER=abc123\x00HOME=/home/test\x00"),
			pattern: "WEG_RUNNER=abc123",
			want:    true,
		},
		{
			name:    "no match",
			data:    []byte("PATH=/usr/bin\x00HOME=/home/test\x00"),
			pattern: "WEG_RUNNER=abc123",
			want:    false,
		},
		{
			name:    "partial match is not match",
			data:    []byte("WEG_RUNNER=abc\x00"),
			pattern: "WEG_RUNNER=abc123",
			want:    false,
		},
		{
			name:    "empty data",
			data:    []byte{},
			pattern: "WEG_RUNNER=abc123",
			want:    false,
		},
		{
			name:    "matching at start",
			data:    []byte("WEG_RUNNER=test\x00OTHER=value\x00"),
			pattern: "WEG_RUNNER=test",
			want:    true,
		},
		{
			name:    "matching at end",
			data:    []byte("OTHER=value\x00WEG_RUNNER=test\x00"),
			pattern: "WEG_RUNNER=test",
			want:    true,
		},
		{
			name:    "matching at end without trailing null",
			data:    []byte("OTHER=value\x00WEG_RUNNER=test"),
			pattern: "WEG_RUNNER=test",
			want:    true,
		},
		{
			name:    "different run ID",
			data:    []byte("WEG_RUNNER=xyz789\x00"),
			pattern: "WEG_RUNNER=abc123",
			want:    false,
		},
		{
			name:    "prefix match in longer value",
			data:    []byte("WEG_RUNNER=abc123extra\x00"),
			pattern: "WEG_RUNNER=abc123",
			want:    true, // Prefix match is valid
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := containsNullDelimited(tt.data, tt.pattern)
			if got != tt.want {
				t.Errorf("containsNullDelimited(%q, %q) = %v, want %v", tt.data, tt.pattern, got, tt.want)
			}
		})
	}
}

func TestManagerFields(t *testing.T) {
	m := &Manager{
		BenchPath:          "/custom/path",
		Verbose:            true,
		ProcessComposePort: 8080,
		RunID:              "myrunid",
	}

	if m.BenchPath != "/custom/path" {
		t.Errorf("BenchPath = %q, want /custom/path", m.BenchPath)
	}
	if !m.Verbose {
		t.Error("Verbose should be true")
	}
	if m.ProcessComposePort != 8080 {
		t.Errorf("ProcessComposePort = %d, want 8080", m.ProcessComposePort)
	}
	if m.RunID != "myrunid" {
		t.Errorf("RunID = %q, want myrunid", m.RunID)
	}
}

func TestStopTargets(t *testing.T) {
	tag := []byte("PATH=/usr/bin\x00WEG_RUNNER=run1\x00")
	other := []byte("WEG_RUNNER=run2\x00")
	rows := []struct {
		cmd string
		p   procEntry
	}{
		{"process-compose up -f /b/process-compose.yaml", procEntry{PID: 100, PPID: 1}},
		{"/b/env/bin/gunicorn", procEntry{PID: 200, PPID: 100, Environ: tag}},
		{"/b/apps/frappe/node_modules/.bin/esbuild", procEntry{PID: 201, PPID: 200}},
		{"grandchild", procEntry{PID: 202, PPID: 201}},
		{"nvim /b/sites/common_site_config.json", procEntry{PID: 300, PPID: 50}},
		{"/b/env/bin/python -m pylsp", procEntry{PID: 301, PPID: 300}},
		{"/b/env/bin/python -m frappe.utils.bench_helper frappe --site x console", procEntry{PID: 302, PPID: 50}},
		{"/other/env/bin/gunicorn", procEntry{PID: 400, PPID: 1, Environ: other}},
		{"self", procEntry{PID: 500, PPID: 1, Environ: tag}},
	}
	var table []procEntry
	for _, r := range rows {
		table = append(table, r.p)
	}

	got := stopTargets(table, "run1", 500)
	sort.Ints(got)
	if !reflect.DeepEqual(got, []int{200, 201, 202}) {
		t.Errorf("stopTargets = %v, want [200 201 202]", got)
	}
	if got := stopTargets(table, "", 500); len(got) != 0 {
		t.Errorf("empty runID selected %v, want none", got)
	}
}
