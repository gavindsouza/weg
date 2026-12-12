package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

const (
	testRepo    = "gavindsouza/weg"
	oldBytes    = "old weg 0.1.0"
	newBytes    = "new weg 0.2.0"
	testCurrent = "0.1.0"
	testLatest  = "0.2.0"
)

// entry is one member of a test archive.
type entry struct {
	name string
	body string
	kind byte
}

func tarGz(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, e := range entries {
		kind := e.kind
		if kind == 0 {
			kind = tar.TypeReg
		}
		hdr := &tar.Header{Name: e.name, Mode: 0o755, Typeflag: kind}
		if kind == tar.TypeReg {
			hdr.Size = int64(len(e.body))
		}
		if kind == tar.TypeSymlink {
			hdr.Linkname = "/etc/passwd"
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if kind == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sha(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

// seen is one request the fake GitHub received.
type seen struct {
	path   string
	auth   string
	agent  string
	accept string
}

// fixture is a fake GitHub release server, a weg binary in a temp
// directory and a fake runner. Its fields shape the release it serves.
type fixture struct {
	t      *testing.T
	srv    *httptest.Server
	dir    string
	exe    string
	tag    string
	files  map[string][]byte
	urls   map[string]string
	gh     string
	runner *run.Fake

	mu   sync.Mutex
	reqs []seen
}

// newFixture serves release v0.2.0 for linux/amd64 with a good archive and
// checksums file, and no attestation bundle. gh is not installed.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, tag: "v" + testLatest, runner: &run.Fake{}, urls: map[string]string{}}
	f.dir = t.TempDir()
	f.exe = filepath.Join(f.dir, "weg")
	if err := os.WriteFile(f.exe, []byte(oldBytes), 0o755); err != nil {
		t.Fatal(err)
	}
	archive := tarGz(t, entry{name: "LICENSE", body: "license"}, entry{name: "weg", body: newBytes})
	name := archiveName(testLatest, "linux", "amd64")
	f.files = map[string][]byte{
		name: archive,
		checksumsName(testLatest): []byte(sha([]byte("other")) + "  weg_0.2.0_darwin_arm64.tar.gz\n" +
			sha(archive) + "  " + name + "\n"),
	}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	f.runner.Register(`version --json$`, `{"version":"`+testLatest+`"}`, 0)
	return f
}

func (f *fixture) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.reqs = append(f.reqs, seen{
		path: r.URL.Path, auth: r.Header.Get("Authorization"),
		agent: r.Header.Get("User-Agent"), accept: r.Header.Get("Accept"),
	})
	f.mu.Unlock()
	if r.URL.Path == "/repos/"+testRepo+"/releases/latest" {
		f.serveRelease(w)
		return
	}
	body, ok := f.files[strings.TrimPrefix(r.URL.Path, "/dl/")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write(body)
}

func (f *fixture) serveRelease(w http.ResponseWriter) {
	type asset struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	}
	out := struct {
		TagName string  `json:"tag_name"`
		Assets  []asset `json:"assets"`
	}{TagName: f.tag}
	for name := range f.files {
		u, ok := f.urls[name]
		if !ok {
			u = f.srv.URL + "/dl/" + name
		}
		out.Assets = append(out.Assets, asset{Name: name, URL: u})
	}
	if err := json.NewEncoder(w).Encode(out); err != nil {
		f.t.Errorf("serve the release: %v", err)
	}
}

func (f *fixture) requests() []seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]seen(nil), f.reqs...)
}

// guard fails any request to a host other than the fake server's, so no
// test can reach the network.
type guard struct {
	base http.RoundTripper
	host string
	t    *testing.T
}

func (g guard) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != g.host {
		g.t.Errorf("request to %s left the test server", r.URL)
		return nil, fmt.Errorf("test request to %s refused", r.URL)
	}
	return g.base.RoundTrip(r)
}

func (f *fixture) env() Env {
	client := f.srv.Client()
	client.Transport = guard{base: client.Transport, host: f.srv.Listener.Addr().String(), t: f.t}
	return Env{
		HTTP:    client,
		APIBase: f.srv.URL,
		Repo:    testRepo,
		LookPath: func(name string) (string, error) {
			if name == "gh" && f.gh != "" {
				return f.gh, nil
			}
			return "", fmt.Errorf("look up %s: %w", name, fs.ErrNotExist)
		},
		Executable: func() (string, error) { return f.exe, nil },
		GOOS:       "linux",
		GOARCH:     "amd64",
	}
}

func (f *fixture) opts() Options {
	return Options{Current: testCurrent, ReleaseBuild: true, Runner: f.runner, Progress: &bytes.Buffer{}}
}

func (f *fixture) update(opts Options) (Result, error) {
	return Update(context.Background(), f.env(), opts)
}

// listing maps every file in dir to its mode and content.
func listing(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = info.Mode().String() + " " + string(data)
	}
	return out
}

func assertSame(t *testing.T, before, after map[string]string) {
	t.Helper()
	if fmt.Sprint(before) != fmt.Sprint(after) {
		t.Errorf("files changed:\nbefore %v\nafter  %v", before, after)
	}
}

func assertCode(t *testing.T, err error, code string, exit int) *errs.Error {
	t.Helper()
	var e *errs.Error
	if !errors.As(err, &e) {
		t.Fatalf("error = %v, want code %s", err, code)
	}
	if e.Code != code || e.Exit != exit {
		t.Fatalf("error = %v (code %s, exit %d), want code %s, exit %d", err, e.Code, e.Exit, code, exit)
	}
	return e
}

func assertBytes(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("%s holds %q, want %q", path, got, want)
	}
}

// stderrRunner answers like its Fake, but a failed Output carries stderr,
// as the real runner's does.
type stderrRunner struct {
	*run.Fake
	stderr string
}

func (r stderrRunner) Output(ctx context.Context, c run.Cmd) ([]byte, error) {
	out, err := r.Fake.Output(ctx, c)
	var exit *run.ExitError
	if errors.As(err, &exit) {
		return out, &run.ExitError{Name: exit.Name, Code: exit.Code, Stderr: []byte(r.stderr)}
	}
	return out, err
}
