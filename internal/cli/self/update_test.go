package self

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/selfupdate"
)

func TestUpdateFlags(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args                []string
		check, attest, json bool
		jq                  string
	}{
		{args: nil},
		{args: []string{"--check"}, check: true},
		{args: []string{"--verify-attestation"}, attest: true},
		{args: []string{"--check", "--json"}, check: true, json: true},
		{args: []string{"--jq", ".latest"}, jq: ".latest"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			t.Parallel()
			ios, _, _, _ := iostreams.Test()
			f := &cmdutil.Factory{IOStreams: ios, Version: "0.1.0", ReleaseBuild: true}
			var got *UpdateOptions
			cmd := NewCmdUpdate(f, func(o *UpdateOptions) error { got = o; return nil })
			cmd.SetArgs(tc.args)
			cmd.SilenceErrors, cmd.SilenceUsage = true, true
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			if got.Check != tc.check || got.VerifyAttestation != tc.attest ||
				got.Output.JSON != tc.json || got.Output.JQ != tc.jq {
				t.Errorf("options = %+v", got)
			}
			if got.Current != "0.1.0" || !got.ReleaseBuild {
				t.Errorf("current %q, release build %v", got.Current, got.ReleaseBuild)
			}
		})
	}
}

func TestUpdateArgumentsAreAUsageError(t *testing.T) {
	t.Parallel()
	ios, _, _, _ := iostreams.Test()
	cmd := NewCmdSelf(&cmdutil.Factory{IOStreams: ios})
	cmd.SetArgs([]string{"update", "x"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	if got := errs.ExitCode(cmd.Execute()); got != errs.ExitUsage {
		t.Fatalf("exit %d", got)
	}
}

// fakeGitHub serves one latest release, tagged tag, and records the paths
// asked for.
type fakeGitHub struct {
	srv *httptest.Server
	mu  sync.Mutex
	got []string
}

func newFakeGitHub(t *testing.T, tag string) *fakeGitHub {
	t.Helper()
	g := &fakeGitHub{}
	g.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		g.got = append(g.got, r.URL.Path)
		g.mu.Unlock()
		if r.URL.Path != "/repos/gavindsouza/weg/releases/latest" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprintf(w, `{"tag_name":%q,"assets":[]}`, tag)
	}))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *fakeGitHub) paths() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.got...)
}

// hostOnly fails any request that is not for the test server.
type hostOnly struct {
	base http.RoundTripper
	host string
}

func (h hostOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != h.host {
		return nil, fmt.Errorf("test request to %s refused", r.URL)
	}
	return h.base.RoundTrip(r)
}

// env points the update at the fake GitHub and at exe as the running weg.
func (g *fakeGitHub) env(exe string) selfupdate.Env {
	client := g.srv.Client()
	client.Transport = hostOnly{base: client.Transport, host: g.srv.Listener.Addr().String()}
	return selfupdate.Env{
		HTTP:    client,
		APIBase: g.srv.URL,
		Repo:    "gavindsouza/weg",
		LookPath: func(name string) (string, error) {
			return "", fmt.Errorf("look up %s: %w", name, fs.ErrNotExist)
		},
		Executable: func() (string, error) { return exe, nil },
		GOOS:       "linux",
		GOARCH:     "amd64",
	}
}

// tempWeg writes a stand-in weg binary into a fresh directory.
func tempWeg(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "weg")
	if err := os.WriteFile(exe, []byte("old weg"), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

type updateRun struct {
	stdout, stderr string
	err            error
	runner         *run.Fake
}

func execUpdate(t *testing.T, env selfupdate.Env, release bool, args ...string) updateRun {
	t.Helper()
	ios, _, out, errOut := iostreams.Test()
	runner := &run.Fake{}
	f := &cmdutil.Factory{IOStreams: ios, Runner: runner, Version: "0.1.0", ReleaseBuild: release}
	cmd := NewCmdUpdate(f, func(o *UpdateOptions) error {
		o.Env = env
		return runUpdate(t.Context(), o)
	})
	cmd.SetArgs(args)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	err := cmd.Execute()
	return updateRun{stdout: out.String(), stderr: errOut.String(), err: err, runner: runner}
}

func TestUpdateCheckJSON(t *testing.T) {
	t.Parallel()
	g := newFakeGitHub(t, "v0.2.0")
	exe := tempWeg(t)
	r := execUpdate(t, g.env(exe), true, "--check", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, r.stdout)
	}
	want := map[string]any{
		"current": "0.1.0", "latest": "0.2.0", "update_available": true, "updated": false,
		"path": exe, "checksum": "not_checked", "attestation": "not_checked",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("JSON = %v\nwant   %v", got, want)
	}
	if p := g.paths(); len(p) != 1 {
		t.Errorf("requests = %v, want only the latest release", p)
	}
	if calls := r.runner.Calls(); len(calls) != 0 {
		t.Errorf("runner calls = %+v, want none", calls)
	}
	if b, err := os.ReadFile(exe); err != nil || string(b) != "old weg" {
		t.Errorf("weg changed: %q, %v", b, err)
	}
}

func TestUpdateCheckText(t *testing.T) {
	t.Parallel()
	for tag, want := range map[string]string{
		"v0.2.0": "weg 0.2.0 is available (this is 0.1.0); install it with: weg self update\n",
		"v0.1.0": "weg 0.1.0 is up to date; the latest release is 0.1.0\n",
	} {
		t.Run(tag, func(t *testing.T) {
			t.Parallel()
			g := newFakeGitHub(t, tag)
			r := execUpdate(t, g.env(tempWeg(t)), true, "--check")
			if r.err != nil {
				t.Fatal(r.err)
			}
			if r.stdout != want {
				t.Errorf("stdout = %q, want %q", r.stdout, want)
			}
		})
	}
}

func TestUpdateCheckJQ(t *testing.T) {
	t.Parallel()
	g := newFakeGitHub(t, "v0.2.0")
	r := execUpdate(t, g.env(tempWeg(t)), true, "--check", "--jq", ".update_available")
	if r.err != nil || r.stdout != "true\n" {
		t.Fatalf("stdout %q, err %v", r.stdout, r.err)
	}
}

func TestUpdateRefusalsExitThree(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, exe, code, hint string
		release               bool
	}{
		{"source build", "", errs.CodeNotReleaseBuild, "go install github.com/gavindsouza/weg@latest", false},
		{"nix", "/nix/store/0abc-weg-0.1.0/bin/weg", errs.CodeManagedInstall, "nix profile upgrade", true},
		{"package manager", "/usr/bin/weg", errs.CodeManagedInstall, "that package manager", true},
		{"unwritable", "", errs.CodeNotWritable, "WEG_INSTALL_DIR=", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			exe := tc.exe
			if tc.code == errs.CodeNotWritable {
				if os.Geteuid() == 0 {
					t.Skip("root can write to a read-only directory")
				}
				exe = tempWeg(t)
				dir := filepath.Dir(exe)
				if err := fsutil.Chmod(dir, 0o555); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = fsutil.Chmod(dir, 0o755) })
			}
			g := newFakeGitHub(t, "v0.2.0")
			r := execUpdate(t, g.env(exe), tc.release, "--json")
			var e *errs.Error
			if !errors.As(r.err, &e) {
				t.Fatalf("error = %v, want *errs.Error", r.err)
			}
			if e.Code != tc.code || e.Exit != errs.ExitRefused || !strings.Contains(e.Hint, tc.hint) {
				t.Errorf("error = %+v, want code %s, exit 3, hint with %q", e, tc.code, tc.hint)
			}
			if r.stdout != "" {
				t.Errorf("stdout = %q, want empty", r.stdout)
			}
			if p := g.paths(); len(p) != 0 {
				t.Errorf("requests = %v, want none", p)
			}
		})
	}
}
