package selfupdate

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/run"
)

func TestUpdateInstallsVerifiedRelease(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var progress bytes.Buffer
	opts := f.opts()
	opts.Progress = &progress
	res, err := f.update(opts)
	if err != nil {
		t.Fatal(err)
	}
	want := Result{
		Current: testCurrent, Latest: testLatest, UpdateAvailable: true, Updated: true,
		Path: f.exe, Checksum: StatusVerified, Attestation: StatusSkipped,
	}
	if res != want {
		t.Errorf("result = %+v, want %+v", res, want)
	}
	assertBytes(t, f.exe, newBytes)
	if got := listing(t, f.dir); len(got) != 1 {
		t.Errorf("files left beside weg: %v", got)
	}
	calls := f.runner.Calls()
	if len(calls) != 1 || calls[0].Name != f.exe || !reflect.DeepEqual(calls[0].Args, []string{"version", "--json"}) {
		t.Errorf("runner calls = %+v, want one %s version --json", calls, f.exe)
	}
	for _, line := range []string{
		"checksum verified: this proves an intact download, not its origin",
		"attestation not checked: gh is not installed",
	} {
		if !strings.Contains(progress.String(), line) {
			t.Errorf("progress lacks %q:\n%s", line, progress.String())
		}
	}
}

func TestUpdateRequestsCarryNoCredentials(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "secret-token")
	t.Setenv("GH_TOKEN", "secret-token")
	f := newFixture(t)
	if _, err := f.update(f.opts()); err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %+v, want the release, the checksums and the archive", reqs)
	}
	for _, r := range reqs {
		if r.auth != "" {
			t.Errorf("%s sent Authorization %q", r.path, r.auth)
		}
		if r.agent != "weg/"+testCurrent {
			t.Errorf("%s sent User-Agent %q", r.path, r.agent)
		}
	}
	if reqs[0].path != "/repos/"+testRepo+"/releases/latest" || reqs[0].accept != "application/vnd.github+json" {
		t.Errorf("first request = %+v, want the latest release with the GitHub media type", reqs[0])
	}
}

func TestChecksumMismatchKeepsOldBinary(t *testing.T) {
	t.Parallel()
	for name, sums := range map[string]string{
		"mismatch":     strings.Repeat("0", 64) + "  weg_0.2.0_linux_amd64.tar.gz\n",
		"missing line": strings.Repeat("0", 64) + "  weg_0.2.0_darwin_arm64.tar.gz\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.files[checksumsName(testLatest)] = []byte(sums)
			before := listing(t, f.dir)
			_, err := f.update(f.opts())
			e := assertCode(t, err, errs.CodeChecksumMismatch, errs.ExitFailure)
			if !strings.Contains(e.Message, "nothing was replaced") {
				t.Errorf("message = %q", e.Message)
			}
			assertSame(t, before, listing(t, f.dir))
			assertBytes(t, f.exe, oldBytes)
			if calls := f.runner.Calls(); len(calls) != 0 {
				t.Errorf("runner calls = %+v, want none", calls)
			}
		})
	}
}

func TestFailedVersionRollsBack(t *testing.T) {
	t.Parallel()
	for name, register := range map[string]func(*run.Fake){
		"version exits 1":  func(r *run.Fake) { r.Register(`version --json$`, "", 1) },
		"version mismatch": func(r *run.Fake) { r.Register(`version --json$`, `{"version":"2.0.9"}`, 0) },
		"version not json": func(r *run.Fake) { r.Register(`version --json$`, "weg version 0.2.0", 0) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.runner = &run.Fake{}
			register(f.runner)
			before := listing(t, f.dir)
			res, err := f.update(f.opts())
			e := assertCode(t, err, errs.CodeFailure, errs.ExitFailure)
			if !strings.Contains(e.Message, "rolled back and the old weg is in place") {
				t.Errorf("message = %q", e.Message)
			}
			if res.Updated {
				t.Error("result says updated")
			}
			assertSame(t, before, listing(t, f.dir))
			assertBytes(t, f.exe, oldBytes)
		})
	}
}

func TestManagedInstallRefusedBeforeHTTP(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		exe, hint string
	}{
		{"/nix/store/0abc-weg-0.1.0/bin/weg", "installed by Nix: update the flake input or run nix profile upgrade"},
		{"/usr/bin/weg", "installed by a package manager: update it with that package manager"},
		{"/bin/weg", "installed by a package manager"},
		{"/usr/sbin/weg", "installed by a package manager"},
		{"/opt/homebrew/Cellar/weg/0.1.0/bin/weg", "installed by a package manager"},
		{"/usr/local/Cellar/weg/0.1.0/bin/weg", "installed by a package manager"},
		{"/home/linuxbrew/.linuxbrew/bin/weg", "installed by a package manager"},
	} {
		t.Run(tc.exe, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.exe = tc.exe
			for _, check := range []bool{false, true} {
				opts := f.opts()
				opts.Check = check
				_, err := f.update(opts)
				e := assertCode(t, err, errs.CodeManagedInstall, errs.ExitRefused)
				if !strings.Contains(e.Hint, tc.hint) {
					t.Errorf("hint = %q, want %q", e.Hint, tc.hint)
				}
			}
			if reqs := f.requests(); len(reqs) != 0 {
				t.Errorf("requests = %+v, want none", reqs)
			}
		})
	}
}

func TestUnwritableDirRefused(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root can write to a read-only directory")
	}
	f := newFixture(t)
	if err := fsutil.Chmod(f.dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fsutil.Chmod(f.dir, 0o755) })
	before := listing(t, f.dir)
	_, err := f.update(f.opts())
	e := assertCode(t, err, errs.CodeNotWritable, errs.ExitRefused)
	if !strings.Contains(e.Hint, "WEG_INSTALL_DIR="+f.dir+" sh install.sh") || !strings.Contains(e.Hint, "~/.local/bin") {
		t.Errorf("hint = %q", e.Hint)
	}
	assertSame(t, before, listing(t, f.dir))
	if reqs := f.requests(); len(reqs) != 0 {
		t.Errorf("requests = %+v, want none", reqs)
	}
}

func TestNotReleaseBuildRefusedBeforeHTTP(t *testing.T) {
	t.Parallel()
	for _, check := range []bool{false, true} {
		f := newFixture(t)
		opts := f.opts()
		opts.ReleaseBuild = false
		opts.Check = check
		_, err := f.update(opts)
		e := assertCode(t, err, errs.CodeNotReleaseBuild, errs.ExitRefused)
		if !strings.Contains(e.Hint, "go install github.com/gavindsouza/weg@latest") {
			t.Errorf("hint = %q", e.Hint)
		}
		if reqs := f.requests(); len(reqs) != 0 {
			t.Errorf("check=%v: requests = %+v, want none", check, reqs)
		}
	}
}

func TestCheckOnlyReports(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.gh = "/fake/bin/gh"
	before := listing(t, f.dir)
	opts := f.opts()
	opts.Check = true
	res, err := f.update(opts)
	if err != nil {
		t.Fatal(err)
	}
	want := Result{
		Current: testCurrent, Latest: testLatest, UpdateAvailable: true, Path: f.exe,
		Checksum: StatusNotChecked, Attestation: StatusNotChecked,
	}
	if res != want {
		t.Errorf("result = %+v, want %+v", res, want)
	}
	if reqs := f.requests(); len(reqs) != 1 {
		t.Errorf("requests = %+v, want one GET of the latest release", reqs)
	}
	if calls := f.runner.Calls(); len(calls) != 0 {
		t.Errorf("runner calls = %+v, want none", calls)
	}
	assertSame(t, before, listing(t, f.dir))
}

func TestNotNewerChangesNothing(t *testing.T) {
	t.Parallel()
	for _, tag := range []string{"v0.1.0", "v0.0.1-alpha.10", "v0.1.0-rc.1"} {
		t.Run(tag, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.tag = tag
			before := listing(t, f.dir)
			res, err := f.update(f.opts())
			if err != nil {
				t.Fatal(err)
			}
			if res.UpdateAvailable || res.Updated || res.Latest != strings.TrimPrefix(tag, "v") {
				t.Errorf("result = %+v", res)
			}
			if reqs := f.requests(); len(reqs) != 1 {
				t.Errorf("requests = %+v, want only the latest release", reqs)
			}
			if calls := f.runner.Calls(); len(calls) != 0 {
				t.Errorf("runner calls = %+v, want none", calls)
			}
			assertSame(t, before, listing(t, f.dir))
		})
	}
}

// tempDir points the system temporary directory at a fresh directory, so
// a test sees every file the attestation check writes there.
func tempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	return dir
}

func TestGhVerifiesAttestation(t *testing.T) {
	f := newFixture(t)
	tmp := tempDir(t)
	f.gh = "/fake/bin/gh"
	f.files[bundleName(testLatest)] = []byte(`{"bundle":true}`)
	f.runner.Register(`^/fake/bin/gh attestation verify `, "", 0)
	res, err := f.update(f.opts())
	if err != nil {
		t.Fatal(err)
	}
	if res.Attestation != StatusVerified || !res.Updated {
		t.Errorf("result = %+v", res)
	}
	calls := f.runner.Calls()
	if len(calls) != 2 {
		t.Fatalf("runner calls = %+v, want gh then version", calls)
	}
	args := calls[0].Args
	want := []string{
		"attestation", "verify", args[2],
		"--repo", testRepo,
		"--signer-workflow", testRepo + "/.github/workflows/release.yml",
		"--source-ref", "refs/tags/v" + testLatest,
		"--deny-self-hosted-runners",
		"--bundle", args[len(args)-1],
	}
	if !reflect.DeepEqual(args, want) {
		t.Errorf("gh args = %q\nwant      %q", args, want)
	}
	for _, p := range []string{args[2], args[len(args)-1]} {
		if filepath.Dir(p) != tmp {
			t.Errorf("gh read %s, outside the temporary directory", p)
		}
	}
	if left := listing(t, tmp); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
	assertBytes(t, f.exe, newBytes)
}

func TestGhWithoutBundleFetchesNone(t *testing.T) {
	f := newFixture(t)
	tempDir(t)
	f.gh = "/fake/bin/gh"
	f.runner.Register(`^/fake/bin/gh attestation verify `, "", 0)
	if _, err := f.update(f.opts()); err != nil {
		t.Fatal(err)
	}
	if args := f.runner.Calls()[0].Args; args[len(args)-1] != "--deny-self-hosted-runners" {
		t.Errorf("gh args = %q, want no --bundle", args)
	}
}

func TestGhRejectionKeepsOldBinary(t *testing.T) {
	f := newFixture(t)
	tmp := tempDir(t)
	f.gh = "/fake/bin/gh"
	f.files[bundleName(testLatest)] = []byte(`{"bundle":true}`)
	f.runner.Register(`^/fake/bin/gh attestation verify `, "", 1)
	before := listing(t, f.dir)
	opts := f.opts()
	opts.Runner = stderrRunner{Fake: f.runner, stderr: "Error: no attestations found\n"}
	_, err := f.update(opts)
	e := assertCode(t, err, errs.CodeAttestationFailed, errs.ExitFailure)
	if !strings.Contains(e.Message, "no attestations found") || !strings.Contains(e.Hint, "gh auth status") {
		t.Errorf("error = %q, hint %q", e.Message, e.Hint)
	}
	assertSame(t, before, listing(t, f.dir))
	assertBytes(t, f.exe, oldBytes)
	if left := listing(t, tmp); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
	if calls := f.runner.Calls(); len(calls) != 1 {
		t.Errorf("runner calls = %+v, want only gh", calls)
	}
}

func TestGhAbsentRequiredRefuses(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	before := listing(t, f.dir)
	opts := f.opts()
	opts.RequireAttestation = true
	_, err := f.update(opts)
	e := assertCode(t, err, errs.CodeAttestationFailed, errs.ExitFailure)
	if !strings.Contains(e.Hint, "install gh") {
		t.Errorf("hint = %q", e.Hint)
	}
	assertSame(t, before, listing(t, f.dir))
	if calls := f.runner.Calls(); len(calls) != 0 {
		t.Errorf("runner calls = %+v, want none", calls)
	}
}

func TestPlainHTTPAssetRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	name := archiveName(testLatest, "linux", "amd64")
	f.urls[name] = "http://" + f.srv.Listener.Addr().String() + "/dl/" + name
	before := listing(t, f.dir)
	_, err := f.update(f.opts())
	e := assertCode(t, err, errs.CodeFailure, errs.ExitFailure)
	if !strings.Contains(e.Message, "only over https") {
		t.Errorf("message = %q", e.Message)
	}
	if reqs := f.requests(); len(reqs) != 1 {
		t.Errorf("requests = %+v, want only the latest release", reqs)
	}
	assertSame(t, before, listing(t, f.dir))
}

func TestReleaseErrorsChangeNothing(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*fixture){
		"no archive for the platform": func(f *fixture) { delete(f.files, archiveName(testLatest, "linux", "amd64")) },
		"no checksums file":           func(f *fixture) { delete(f.files, checksumsName(testLatest)) },
		"tag is not a version":        func(f *fixture) { f.tag = "nightly" },
		"archive download fails": func(f *fixture) {
			f.urls[archiveName(testLatest, "linux", "amd64")] = f.srv.URL + "/dl/missing"
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			change(f)
			before := listing(t, f.dir)
			_, err := f.update(f.opts())
			_ = assertCode(t, err, errs.CodeFailure, errs.ExitFailure)
			assertSame(t, before, listing(t, f.dir))
		})
	}
}

func TestOversizedReleaseJSONRefused(t *testing.T) {
	f := newFixture(t)
	old := maxReleaseJSON
	maxReleaseJSON = 8
	t.Cleanup(func() { maxReleaseJSON = old })
	_, err := f.update(f.opts())
	if err == nil || !strings.Contains(err.Error(), "larger than weg accepts") {
		t.Errorf("error = %v, want a size refusal", err)
	}
}

func TestExtractWeg(t *testing.T) {
	t.Parallel()
	got, err := extractWeg(tarGz(t, entry{name: "README.md", body: "x"}, entry{name: "./weg", body: "bin"}))
	if err != nil || string(got) != "bin" {
		t.Errorf("extract = %q, %v", got, err)
	}
	for name, archive := range map[string][]byte{
		"no weg":     tarGz(t, entry{name: "README.md", body: "x"}),
		"symlink":    tarGz(t, entry{name: "weg", kind: '2'}),
		"not gzip":   []byte("plain"),
		"nested weg": tarGz(t, entry{name: "bin/weg", body: "bin"}),
	} {
		if _, err := extractWeg(archive); err == nil {
			t.Errorf("%s: extract succeeded", name)
		}
	}
}

func TestRenderText(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		res  Result
		want string
	}{
		{
			Result{
				Current: "0.1.0", Latest: "0.2.0", UpdateAvailable: true, Updated: true, Path: "/x/weg",
				Checksum: StatusVerified, Attestation: StatusSkipped,
			},
			"Updated weg from 0.1.0 to 0.2.0 at /x/weg\nchecksum: verified\nattestation: skipped\n",
		},
		{
			Result{Current: "0.1.0", Latest: "0.2.0", UpdateAvailable: true},
			"weg 0.2.0 is available (this is 0.1.0); install it with: weg self update\n",
		},
		{
			Result{Current: "0.1.0", Latest: "0.1.0"},
			"weg 0.1.0 is up to date; the latest release is 0.1.0\n",
		},
	} {
		var b bytes.Buffer
		if err := tc.res.RenderText(&b, false); err != nil {
			t.Fatal(err)
		}
		if b.String() != tc.want {
			t.Errorf("RenderText = %q, want %q", b.String(), tc.want)
		}
	}
}

func TestDefaultEnv(t *testing.T) {
	t.Parallel()
	env := DefaultEnv()
	if env.APIBase != "https://api.github.com" || env.Repo != testRepo {
		t.Errorf("env = %+v", env)
	}
	if env.HTTP == nil || env.HTTP.Timeout == 0 || env.HTTP.CheckRedirect == nil {
		t.Errorf("client = %+v, want a timeout and an https redirect policy", env.HTTP)
	}
	exe, err := env.Executable()
	if err != nil || !filepath.IsAbs(exe) {
		t.Errorf("executable = %q, %v", exe, err)
	}
}

func TestHTTPSRedirects(t *testing.T) {
	t.Parallel()
	req := func(raw string) *http.Request {
		r, err := http.NewRequestWithContext(context.Background(), http.MethodGet, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if err := httpsRedirects(req("http://example.invalid/x"), nil); err == nil {
		t.Error("redirect to http allowed")
	}
	if err := httpsRedirects(req("https://example.invalid/x"), nil); err != nil {
		t.Errorf("redirect to https refused: %v", err)
	}
	via := make([]*http.Request, 10)
	if err := httpsRedirects(req("https://example.invalid/x"), via); err == nil {
		t.Error("eleventh redirect allowed")
	}
}

func TestUpdateHonoursCancel(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx, cancel := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer cancel()
	before := listing(t, f.dir)
	if _, err := Update(ctx, f.env(), f.opts()); err == nil {
		t.Error("update with a cancelled context succeeded")
	}
	assertSame(t, before, listing(t, f.dir))
}
