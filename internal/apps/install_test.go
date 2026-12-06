package apps

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestBenchProcessArgv(t *testing.T) {
	tests := []struct {
		name   string
		devbox func(t *testing.T, bench string)
		want   func(bench string) []string
	}{
		{
			name:   "without devbox.json runs the program directly",
			devbox: func(*testing.T, string) {},
			want: func(string) []string {
				return []string{"uv", "pip", "install", "-e", "/apps/x"}
			},
		},
		{
			name: "with devbox.json runs behind devbox run",
			devbox: func(t *testing.T, bench string) {
				if err := os.WriteFile(filepath.Join(bench, "devbox.json"), []byte("{}\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want: func(bench string) []string {
				return []string{"devbox", "run", "-c", bench, "--", "uv", "pip", "install", "-e", "/apps/x"}
			},
		},
		{
			name: "a devbox.json directory is not a devbox config",
			devbox: func(t *testing.T, bench string) {
				if err := os.Mkdir(filepath.Join(bench, "devbox.json"), 0o750); err != nil {
					t.Fatal(err)
				}
			},
			want: func(string) []string {
				return []string{"uv", "pip", "install", "-e", "/apps/x"}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bench := t.TempDir()
			tt.devbox(t, bench)
			c := benchProcess(bench, "uv", "pip", "install", "-e", "/apps/x")
			argv := append([]string{c.Name}, c.Args...)
			if want := tt.want(bench); !reflect.DeepEqual(argv, want) {
				t.Errorf("argv = %q, want %q", argv, want)
			}
			if c.Dir != bench {
				t.Errorf("dir = %s, want the bench root %s", c.Dir, bench)
			}
		})
	}
}

func TestRunInBenchCarriesCapturedOutput(t *testing.T) {
	bench := t.TempDir()
	err := runInBench(bench, false, "sh", "-c", "echo out; echo err >&2; exit 3")
	if err == nil {
		t.Fatal("want an error from a failing command")
	}
	msg := err.Error()
	if !strings.HasPrefix(msg, "sh failed: ") || !strings.Contains(msg, "\nOutput:\nout\nerr\n") {
		t.Errorf("error = %q, want the command name and its captured output", msg)
	}
	if err := runInBench(bench, false, "sh", "-c", "pwd > where"); err != nil {
		t.Fatal(err)
	}
	where, readErr := os.ReadFile(filepath.Join(bench, "where"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if got := strings.TrimSpace(string(where)); got != bench {
		t.Errorf("ran in %s, want the bench root %s", got, bench)
	}
}
