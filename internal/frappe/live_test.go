package frappe

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/gavindsouza/weg/internal/run"
)

// The environment that turns TestProbeLive on and picks its case.
const (
	liveBenchEnv   = "WEG_LIVE_PROBE_BENCH"
	liveWrapperEnv = "WEG_LIVE_PROBE_WRAPPER"
	liveWantEnv    = "WEG_LIVE_PROBE_WANT"
)

// TestProbeLive runs the probe against a real bench's interpreter behind
// one wrapper and checks the channel the reply came on. It runs only when
// WEG_LIVE_PROBE_BENCH names a bench with env/bin/python; the real-Frappe
// job sets it. A wrapper that is not on PATH fails the test.
func TestProbeLive(t *testing.T) {
	bench := os.Getenv(liveBenchEnv)
	if bench == "" {
		t.Skip(liveBenchEnv + " is not set")
	}
	dir, err := filepath.Abs(bench)
	if err != nil {
		t.Fatal(err)
	}
	want := os.Getenv(liveWantEnv)
	if want != "fd3" && want != "file" {
		t.Fatalf("%s = %q, want fd3 or file", liveWantEnv, want)
	}
	name := os.Getenv(liveWrapperEnv)
	wrapper := liveWrapper(t, dir, name)
	if len(wrapper) > 0 {
		if _, lookErr := run.LookPath(wrapper[0]); lookErr != nil {
			t.Fatalf("wrapper %s: %s is not on PATH: %v", name, wrapper[0], lookErr)
		}
	}
	var stdout, stderr bytes.Buffer
	c := &Client{
		Bench:    Bench{Dir: dir, Wrapper: wrapper},
		Runner:   run.Exec{},
		CacheDir: t.TempDir(),
		Stdout:   &stdout,
		Stderr:   &stderr,
	}
	probe, err := c.Probe(t.Context())
	if err != nil {
		t.Fatalf("wrapper %s: probe: %v (stderr %q)", name, err, stderr.String())
	}
	t.Logf("probe: wrapper %s: channel %s, python %s", name, probe.Channel, probe.Python)
	if probe.Channel != want {
		t.Errorf("wrapper %s: channel = %q, want %q (stderr %q)", name, probe.Channel, want, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("wrapper %s: the probe printed %q on stdout", name, stdout.String())
	}
}

// liveWrapper returns the argv prefix WEG_LIVE_PROBE_WRAPPER names for the
// bench at dir.
func liveWrapper(t *testing.T, dir, name string) []string {
	t.Helper()
	switch name {
	case "none":
		return nil
	case "devbox":
		// The resolver's own choice, so the test covers what weg runs.
		w := benchAt(dir).Wrapper
		if len(w) == 0 {
			t.Fatalf("wrapper devbox: %s has no devbox.json", dir)
		}
		return w
	case "uv":
		return []string{"uv", "run", "--no-project", "--python", filepath.Join(dir, "env", "bin", "python"), "--"}
	case "close-fd3":
		return []string{"sh", "-c", `exec 3>&-; exec "$@"`, "sh"}
	case "devnull-fd3":
		return []string{"sh", "-c", `exec 3>/dev/null; exec "$@"`, "sh"}
	}
	t.Fatalf("%s = %q, want none, devbox, uv, close-fd3 or devnull-fd3", liveWrapperEnv, name)
	return nil
}
