package compat

import (
	"bytes"
	"context"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/run"
)

var resolvedLine = regexp.MustCompile(`resolves to: \S+?@(\S+)`)

// TestDevboxPackagesLive asks devbox which version each spec resolves to and
// compares the result with testdata/devbox-resolved.golden.
func TestDevboxPackagesLive(t *testing.T) {
	if os.Getenv("WEG_LIVE_DEVBOX") != "1" {
		t.Skip("set WEG_LIVE_DEVBOX=1 to query devbox over the network")
	}
	home := t.TempDir()
	env := append(os.Environ(), "HOME="+home, "XDG_CACHE_HOME="+home+"/cache")
	seen := map[string]bool{}
	var out strings.Builder
	for _, major := range Supported() {
		p, err := Lookup(major)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range DevboxPackages(p) {
			if seen[spec] {
				continue
			}
			seen[spec] = true
			got := searchSpec(t, env, spec)
			out.WriteString(spec + " -> " + got + "\n")
			t.Logf("%s -> %s", spec, got)
		}
	}
	const path = "testdata/devbox-resolved.golden"
	if *update {
		if err := os.WriteFile(path, []byte(out.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != out.String() {
		t.Errorf("resolved versions differ from %s (run with -update):\n%s", path, out.String())
	}
}

func searchSpec(t *testing.T, env []string, spec string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var stdout, stderr bytes.Buffer
	err := run.Exec{}.Run(ctx, run.Cmd{
		Name: "devbox", Args: []string{"search", spec}, Env: env,
		Stdout: &stdout, Stderr: &stderr,
	})
	if err != nil {
		t.Fatalf("devbox search %s: %v\n%s", spec, err, stderr.String())
	}
	m := resolvedLine.FindStringSubmatch(stdout.String())
	if m == nil {
		t.Fatalf("devbox search %s: no resolved version in output:\n%s", spec, stdout.String())
	}
	return m[1]
}
