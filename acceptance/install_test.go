//go:build linux

package acceptance

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/run"
)

// The fake release scripts/install.sh installs from.
const (
	installTag     = "v9.9.9"
	installVersion = "9.9.9"
	installBundle  = "weg_" + installVersion + "_attestation.sigstore.json"
	installSums    = "weg_" + installVersion + "_checksums.txt"
	fakeWegScript  = "#!/bin/sh\necho 'weg version " + installVersion + "'\n"
	installTimeout = time.Minute
)

// installTools are the only programs on the script's PATH, each linked
// into one directory, so neither a real gh nor anything else on the
// machine's PATH is reachable.
var installTools = []string{
	"sh", "curl", "tar", "gzip", "sha256sum", "awk", "mktemp", "uname",
	"cp", "mv", "chmod", "mkdir", "rm", "cat", "sed", "grep",
}

// installArchive is the release archive for the machine the test runs on.
func installArchive(t *testing.T) string {
	t.Helper()
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skipf("weg ships no build for linux/%s", runtime.GOARCH)
	}
	return "weg_" + installVersion + "_linux_" + runtime.GOARCH + ".tar.gz"
}

// release is what the fake release server serves under /download/<tag>/.
// A nil bundle answers 404, as a release without one does.
type release struct {
	archive []byte
	sums    []byte
	bundle  []byte
}

// goodRelease builds an archive holding an executable weg that prints its
// version, and a checksums file that matches it.
func goodRelease(t *testing.T) release {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct {
		name, body string
		mode       int64
	}{
		{"weg", fakeWegScript, 0o755},
		{"README.md", "weg\n", 0o644},
	} {
		hdr := &tar.Header{Name: f.name, Mode: f.mode, Size: int64(len(f.body)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(f.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	sums := fmt.Sprintf("%x  %s\n%x  %s\n",
		sha256.Sum256([]byte("another archive")), "weg_"+installVersion+"_darwin_arm64.tar.gz",
		sha256.Sum256(buf.Bytes()), installArchive(t))
	return release{archive: buf.Bytes(), sums: []byte(sums)}
}

// releaseServer serves rel over local TLS the way GitHub serves releases:
// /latest redirects to /tag/<tag> and assets live under /download/<tag>/.
// It fails the test on a request for any other host, and returns the
// paths it was asked for.
func releaseServer(t *testing.T, rel release) (*httptest.Server, func() []string) {
	t.Helper()
	var (
		mu    sync.Mutex
		paths []string
	)
	assets := map[string][]byte{installArchive(t): rel.archive, installSums: rel.sums}
	if rel.bundle != nil {
		assets[installBundle] = rel.bundle
	}
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != srv.Listener.Addr().String() {
			t.Errorf("request for another host: %s %s", r.Host, r.URL)
			http.Error(w, "wrong host", http.StatusForbidden)
			return
		}
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		switch p := r.URL.Path; {
		case p == "/latest":
			http.Redirect(w, r, srv.URL+"/tag/"+installTag, http.StatusFound)
		case p == "/tag/"+installTag:
			w.WriteHeader(http.StatusOK)
		case strings.HasPrefix(p, "/download/"+installTag+"/"):
			body, ok := assets[strings.TrimPrefix(p, "/download/"+installTag+"/")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(paths)
	}
}

// installEnv is one run of scripts/install.sh in a scratch tree: HOME,
// the XDG directories and TMPDIR all live under root.
type installEnv struct {
	root, home, tmpdir, shims, ghArgv string
	url                               string
	extra                             []string
	pathDirs                          []string
}

func newInstallEnv(t *testing.T, srv *httptest.Server) *installEnv {
	t.Helper()
	root := t.TempDir()
	e := &installEnv{
		root:   root,
		home:   filepath.Join(root, "home"),
		tmpdir: filepath.Join(root, "tmp"),
		shims:  filepath.Join(root, "shims"),
		ghArgv: filepath.Join(root, "gh-argv"),
	}
	tools := filepath.Join(root, "tools")
	for _, d := range []string{e.home, e.tmpdir, e.shims, tools} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range installTools {
		path, err := run.LookPath(name)
		if err != nil {
			t.Fatalf("the install test needs %s on PATH: %v", name, err)
		}
		if err = os.Symlink(path, filepath.Join(tools, name)); err != nil {
			t.Fatal(err)
		}
	}
	e.pathDirs = []string{e.shims, tools}
	if srv != nil {
		e.url = srv.URL
		ca := filepath.Join(root, "ca.pem")
		block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
		if err := os.WriteFile(ca, block, 0o644); err != nil {
			t.Fatal(err)
		}
		e.extra = append(e.extra, "CURL_CA_BUNDLE="+ca, "SSL_CERT_FILE="+ca)
	}
	// Any request that is not for the local release server goes to a
	// proxy that fails the test, so nothing reaches the network.
	trap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("request for another host: %s %s", r.Method, r.Host)
		http.Error(w, "no network in tests", http.StatusForbidden)
	}))
	t.Cleanup(trap.Close)
	for _, v := range []string{"https_proxy", "HTTPS_PROXY", "http_proxy", "ALL_PROXY"} {
		e.extra = append(e.extra, v+"="+trap.URL)
	}
	e.extra = append(e.extra, "no_proxy=127.0.0.1", "NO_PROXY=127.0.0.1")
	return e
}

// shim writes an executable shell script named name into the shim
// directory, which comes first on PATH.
func (e *installEnv) shim(t *testing.T, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.shims, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// ghShim records gh's arguments one per line and exits with code.
func (e *installEnv) ghShim(t *testing.T, code int) {
	t.Helper()
	e.shim(t, "gh", fmt.Sprintf("for a; do printf '%%s\\n' \"$a\"; done > '%s'\nexit %d\n", e.ghArgv, code))
}

// install runs scripts/install.sh with only the scratch tree's
// environment plus vars, and returns its exit code and standard error.
// It fails the test when the run leaves anything but installDir/weg
// behind outside HOME, or leaves TMPDIR non-empty.
func (e *installEnv) install(t *testing.T, installDir string, vars ...string) (int, string) {
	t.Helper()
	script, err := filepath.Abs("../scripts/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	env := []string{
		"HOME=" + e.home,
		"XDG_CONFIG_HOME=" + filepath.Join(e.home, ".config"),
		"XDG_DATA_HOME=" + filepath.Join(e.home, ".local", "share"),
		"XDG_CACHE_HOME=" + filepath.Join(e.home, ".cache"),
		"XDG_STATE_HOME=" + filepath.Join(e.home, ".local", "state"),
		"TMPDIR=" + e.tmpdir,
		"PATH=" + strings.Join(e.pathDirs, ":"),
	}
	if e.url != "" {
		env = append(env, "WEG_RELEASES_URL="+e.url)
	}
	env = append(append(env, e.extra...), vars...)
	before := walkTree(t, e.root)
	ctx, cancel := context.WithTimeout(t.Context(), installTimeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	err = run.Exec{}.Run(ctx, run.Cmd{
		Name: filepath.Join(e.root, "tools", "sh"), Args: []string{script},
		Dir: e.root, Env: env, Stdout: &stdout, Stderr: &stderr,
	})
	code := 0
	var exit *run.ExitError
	switch {
	case errors.As(err, &exit):
		code = exit.Code
	case err != nil:
		t.Fatal(err)
	}
	t.Logf("install.sh exited %d, stderr:\n%s", code, stderr.String())
	if stdout.Len() > 0 {
		t.Errorf("install.sh wrote to stdout, want stderr only:\n%s", stdout.String())
	}
	for _, p := range walkTree(t, e.root) {
		if slices.Contains(before, p) || p == e.ghArgv || p == filepath.Join(installDir, "weg") ||
			strings.HasPrefix(installDir+string(filepath.Separator), p+string(filepath.Separator)) {
			continue
		}
		t.Errorf("install.sh left %s behind", p)
	}
	left, err := os.ReadDir(e.tmpdir)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) > 0 {
		t.Errorf("install.sh left %d entries in TMPDIR, want none: %v", len(left), left[0].Name())
	}
	return code, stderr.String()
}

// walkTree lists every path under root.
func walkTree(t *testing.T, root string) []string {
	t.Helper()
	var paths []string
	err := filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
		paths = append(paths, p)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

// assertInstalled checks that path is an executable regular file.
func assertInstalled(t *testing.T, path string) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("weg was not installed: %v", err)
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
		t.Fatalf("%s is %v, want an executable file", path, fi.Mode())
	}
}

// assertNotInstalled checks that nothing exists at path.
func assertNotInstalled(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%s exists after a refused install (err %v)", path, err)
	}
}

func assertStderr(t *testing.T, stderr string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(stderr, w) {
			t.Errorf("stderr lacks %q", w)
		}
	}
}

// A good release installs into ~/.local/bin, says the attestation was not
// checked without gh, and prints the PATH line for a directory not on PATH.
func TestInstallGood(t *testing.T) {
	t.Parallel()
	srv, requested := releaseServer(t, goodRelease(t))
	e := newInstallEnv(t, srv)
	dir := filepath.Join(e.home, ".local", "bin")
	code, stderr := e.install(t, dir)
	if code != 0 {
		t.Fatalf("exit %d, want 0", code)
	}
	assertInstalled(t, filepath.Join(dir, "weg"))
	assertStderr(t, stderr,
		"Checksum verified: "+installArchive(t),
		"attestation not checked: gh not found",
		"weg version "+installVersion,
		`Add weg to your PATH: export PATH="`+dir+`:$PATH"`)
	want := []string{
		"/latest", "/tag/" + installTag, "/download/" + installTag + "/" + installArchive(t),
		"/download/" + installTag + "/" + installSums, "/download/" + installTag + "/" + installBundle,
	}
	if got := requested(); !slices.Equal(got, want) {
		t.Errorf("requested %q, want %q", got, want)
	}
}

// An archive changed after its checksum was published is refused before
// anything is extracted or installed.
func TestInstallTamperedArchive(t *testing.T) {
	t.Parallel()
	rel := goodRelease(t)
	rel.archive = slices.Clone(rel.archive)
	rel.archive[len(rel.archive)/2] ^= 0xff
	srv, _ := releaseServer(t, rel)
	e := newInstallEnv(t, srv)
	dir := filepath.Join(e.home, ".local", "bin")
	code, stderr := e.install(t, dir)
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	assertStderr(t, stderr, "checksum mismatch for "+installArchive(t)+": nothing was installed")
	assertNotInstalled(t, filepath.Join(dir, "weg"))
	assertNotInstalled(t, dir)
}

// A checksums file without a line for the archive is a mismatch too.
func TestInstallChecksumMissing(t *testing.T) {
	t.Parallel()
	rel := goodRelease(t)
	rel.sums = []byte(strings.SplitAfter(string(rel.sums), "\n")[0])
	srv, _ := releaseServer(t, rel)
	e := newInstallEnv(t, srv)
	dir := filepath.Join(e.home, ".local", "bin")
	code, stderr := e.install(t, dir)
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	assertStderr(t, stderr, "checksum mismatch for "+installArchive(t))
	assertNotInstalled(t, filepath.Join(dir, "weg"))
}

// A platform weg ships no build for is refused before any download.
func TestInstallUnsupportedPlatform(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, os, arch string }{
		{"freebsd", "FreeBSD", "amd64"},
		{"intel-mac", "Darwin", "x86_64"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv, requested := releaseServer(t, goodRelease(t))
			e := newInstallEnv(t, srv)
			e.shim(t, "uname", fmt.Sprintf("case $1 in -s) echo %s ;; -m) echo %s ;; esac\n", tc.os, tc.arch))
			dir := filepath.Join(e.home, ".local", "bin")
			code, stderr := e.install(t, dir)
			if code != 1 {
				t.Fatalf("exit %d, want 1", code)
			}
			assertStderr(t, stderr, "unsupported platform", "go install github.com/gavindsouza/weg@latest")
			assertNotInstalled(t, filepath.Join(dir, "weg"))
			if got := requested(); len(got) > 0 {
				t.Errorf("requested %q, want nothing", got)
			}
		})
	}
}

// A releases URL that is not https:// is refused.
func TestInstallRefusesHTTP(t *testing.T) {
	t.Parallel()
	e := newInstallEnv(t, nil)
	dir := filepath.Join(e.home, ".local", "bin")
	code, stderr := e.install(t, dir, "WEG_RELEASES_URL=http://127.0.0.1:9/releases")
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	assertStderr(t, stderr, "must start with https://")
	assertNotInstalled(t, filepath.Join(dir, "weg"))
}

// With gh on PATH the archive's attestation is verified against the
// release workflow and the exact tag, using the release's bundle when it
// has one; a failed verification installs nothing.
func TestInstallAttestation(t *testing.T) {
	t.Parallel()
	argv := func(e *installEnv, bundle bool) []string {
		ws := e.tmpdir + "/weg-install.*/"
		want := []string{
			"attestation", "verify", ws + installArchive(t), "--repo", "gavindsouza/weg",
			"--signer-workflow", "gavindsouza/weg/.github/workflows/release.yml",
			"--source-ref", "refs/tags/" + installTag, "--deny-self-hosted-runners",
		}
		if bundle {
			want = append(want, "--bundle", ws+installBundle)
		}
		return want
	}
	checkArgv := func(t *testing.T, e *installEnv, want []string) {
		t.Helper()
		raw, err := os.ReadFile(e.ghArgv)
		if err != nil {
			t.Fatalf("gh was not run: %v", err)
		}
		got := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		ok := len(got) == len(want)
		for i := 0; ok && i < len(got); i++ {
			m, err := filepath.Match(want[i], got[i])
			ok = err == nil && m
		}
		if !ok {
			t.Errorf("gh argv\n got %q\nwant %q", got, want)
		}
	}

	t.Run("verified-with-bundle", func(t *testing.T) {
		t.Parallel()
		rel := goodRelease(t)
		rel.bundle = []byte(`{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json"}`)
		srv, _ := releaseServer(t, rel)
		e := newInstallEnv(t, srv)
		e.ghShim(t, 0)
		dir := filepath.Join(e.home, ".local", "bin")
		code, stderr := e.install(t, dir, "WEG_VERSION="+installTag)
		if code != 0 {
			t.Fatalf("exit %d, want 0", code)
		}
		checkArgv(t, e, argv(e, true))
		assertInstalled(t, filepath.Join(dir, "weg"))
		assertStderr(t, stderr, "Attestation verified")
		if strings.Contains(stderr, "attestation not checked") {
			t.Error("stderr says the attestation was not checked although gh verified it")
		}
	})

	t.Run("refused", func(t *testing.T) {
		t.Parallel()
		srv, _ := releaseServer(t, goodRelease(t))
		e := newInstallEnv(t, srv)
		e.ghShim(t, 1)
		dir := filepath.Join(e.home, ".local", "bin")
		code, stderr := e.install(t, dir)
		if code != 1 {
			t.Fatalf("exit %d, want 1", code)
		}
		checkArgv(t, e, argv(e, false))
		assertStderr(t, stderr, "attestation verification failed for "+installArchive(t)+": nothing was installed")
		assertNotInstalled(t, filepath.Join(dir, "weg"))
		assertNotInstalled(t, dir)
	})

	t.Run("opted-out", func(t *testing.T) {
		t.Parallel()
		srv, _ := releaseServer(t, goodRelease(t))
		e := newInstallEnv(t, srv)
		e.ghShim(t, 1)
		dir := filepath.Join(e.home, ".local", "bin")
		code, stderr := e.install(t, dir, "WEG_NO_ATTESTATION=1")
		if code != 0 {
			t.Fatalf("exit %d, want 0", code)
		}
		assertNotInstalled(t, e.ghArgv)
		assertStderr(t, stderr, "attestation not checked")
		assertInstalled(t, filepath.Join(dir, "weg"))
	})
}

// WEG_INSTALL_DIR and WEG_VERSION override the defaults; a directory
// already on PATH gets no PATH line.
func TestInstallDirOverride(t *testing.T) {
	t.Parallel()
	srv, requested := releaseServer(t, goodRelease(t))
	e := newInstallEnv(t, srv)
	dir := filepath.Join(e.root, "opt", "weg", "bin")
	e.pathDirs = append(e.pathDirs, dir)
	code, stderr := e.install(t, dir, "WEG_INSTALL_DIR="+dir, "WEG_VERSION="+installVersion)
	if code != 0 {
		t.Fatalf("exit %d, want 0", code)
	}
	assertInstalled(t, filepath.Join(dir, "weg"))
	assertNotInstalled(t, filepath.Join(e.home, ".local"))
	assertStderr(t, stderr, "Installed "+filepath.Join(dir, "weg"))
	if strings.Contains(stderr, "Add weg to your PATH") {
		t.Error("printed the PATH line for a directory already on PATH")
	}
	if slices.Contains(requested(), "/latest") {
		t.Error("looked up the latest release although WEG_VERSION was set")
	}
}
