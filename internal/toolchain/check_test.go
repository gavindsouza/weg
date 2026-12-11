package toolchain

import (
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/run"
)

func byTool(t *testing.T, got []Status) map[Tool]Status {
	t.Helper()
	m := make(map[Tool]Status, len(got))
	for _, s := range got {
		m[s.Tool] = s
	}
	if len(m) != len(Tools) {
		t.Fatalf("Check reported %v, want one status per tool", got)
	}
	return m
}

func TestCheckReportsManagedToolAndNixOffPath(t *testing.T) {
	sb := newSandbox(t)
	bin := filepath.Join(sb.home, ".local", "share", "weg", "tools", "bin")
	writeExec(t, filepath.Join(bin, "devbox"))
	nix := filepath.Join(sb.home, ".nix-profile", "bin", "nix")
	writeExec(t, nix)
	r := &run.Fake{}
	r.Register(`/devbox version$`, "0.23.0\n", 0)

	got, err := Check(t.Context(), r, sb.env(nil))
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	assertManagedAndNix(t, byTool(t, got), bin, nix)
	r.Verify(t)
	for _, c := range r.Calls() {
		if c.Name == "sudo" || filepath.Base(c.Name) == "nix" {
			t.Errorf("Check ran %s %v", c.Name, c.Args)
		}
	}
	if !slices.Contains(sb.looked, "nix") {
		t.Errorf("Check did not look nix up on PATH: %v", sb.looked)
	}
}

func assertManagedAndNix(t *testing.T, st map[Tool]Status, bin, nix string) {
	t.Helper()
	if d := st[Devbox]; !d.Found || !d.Managed || d.Path != filepath.Join(bin, "devbox") || d.Version != "0.23.0" {
		t.Errorf("devbox = %+v, want found and managed in BinDir at 0.23.0", d)
	}
	if u := st[UV]; u.Found || !u.Installable || !strings.Contains(u.Hint, bin) || !strings.Contains(u.Hint, uvInstall) {
		t.Errorf("uv = %+v, want missing, installable, with BinDir and the upstream command", u)
	}
	if n := st[Nix]; !n.Found || n.Path != nix || n.Managed || n.Installable || n.Version != "" {
		t.Errorf("nix = %+v, want found off PATH in ~/.nix-profile, never managed or probed", n)
	}
}

// fileInfo is a fake executable, for a path a test must not create.
type fileInfo struct{ fs.FileInfo }

func (fileInfo) Mode() fs.FileMode  { return 0o755 }
func (fileInfo) IsDir() bool        { return false }
func (fileInfo) ModTime() time.Time { return time.Time{} }

func TestCheckFindsSystemNixByStatOnly(t *testing.T) {
	sb := newSandbox(t)
	e := sb.env(nil)
	var asked []string
	e.Stat = func(p string) (fs.FileInfo, error) {
		asked = append(asked, p)
		if p == nixPaths[1] {
			return fileInfo{}, nil
		}
		return nil, fs.ErrNotExist
	}
	r := &run.Fake{}

	got, err := Check(t.Context(), r, e)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}

	if n := byTool(t, got)[Nix]; !n.Found || n.Path != "/nix/var/nix/profiles/default/bin/nix" || n.Hint != "" {
		t.Errorf("nix = %+v, want the default profile", n)
	}
	if !slices.Contains(asked, filepath.Join(sb.home, ".nix-profile", "bin", "nix")) {
		t.Errorf("Check did not stat ~/.nix-profile/bin/nix first: %v", asked)
	}
	if calls := r.Calls(); len(calls) != 0 {
		t.Errorf("Check ran %v with no devbox or uv present", calls)
	}
}

func TestCheckOnPathAndMissing(t *testing.T) {
	sb := newSandbox(t)
	sb.onPath["uv"] = "/opt/uv/bin/uv"
	r := &run.Fake{}
	r.Register(`^/opt/uv/bin/uv --version$`, "uv 0.13.10 (0123abc 2026-11-24)\n", 0)

	got, err := Check(t.Context(), r, sb.env(nil))
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	st := byTool(t, got)

	if u := st[UV]; !u.Found || u.Managed || u.Path != "/opt/uv/bin/uv" || u.Version != "0.13.10" || u.Hint != "" {
		t.Errorf("uv = %+v, want found on PATH, not managed", u)
	}
	if d := st[Devbox]; d.Found || !strings.Contains(d.Hint, devboxInstall) {
		t.Errorf("devbox = %+v, want missing with the upstream command", d)
	}
	if n := st[Nix]; n.Found || n.Hint != NixHint() {
		t.Errorf("nix = %+v, want missing with the Nix hint", n)
	}
	if len(sb.outside) != 1 || sb.outside[0] != nixPaths[1] {
		t.Errorf("Check stat'ed %v outside the sandbox, want only the Nix default profile", sb.outside)
	}
}

func TestCheckVersionProbeFailureIsNotAnError(t *testing.T) {
	sb := newSandbox(t)
	sb.onPath["devbox"] = "/opt/devbox"
	r := &run.Fake{}
	r.Register(`devbox version`, "", 1)

	got, err := Check(t.Context(), r, sb.env(nil))
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if d := byTool(t, got)[Devbox]; !d.Found || d.Version != "" {
		t.Errorf("devbox = %+v, want found with no version", d)
	}
}

func TestCheckUnpinnedPlatformIsNotInstallable(t *testing.T) {
	sb := newSandbox(t)
	e := sb.env(nil)
	e.GOARCH = "riscv64"

	got, err := Check(t.Context(), &run.Fake{}, e)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if d := byTool(t, got)[Devbox]; d.Installable || d.Hint != ManualHint(Devbox) {
		t.Errorf("devbox = %+v, want not installable with only the upstream command", d)
	}
}

func TestCheckNeedsHome(t *testing.T) {
	sb := newSandbox(t)
	delete(sb.vars, "HOME")
	if _, err := Check(t.Context(), &run.Fake{}, sb.env(nil)); err == nil {
		t.Fatal("Check without HOME succeeded")
	}
}

func TestParseVersion(t *testing.T) {
	tests := map[string]string{
		"0.23.0\n":                        "0.23.0",
		"uv 0.13.10 (0123abc 2026-11-24)": "0.13.10",
		"":                                "",
		"no version here":                 "",
	}
	for in, want := range tests {
		if got := parseVersion(in); got != want {
			t.Errorf("parseVersion(%q) = %q, want %q", in, got, want)
		}
	}
}
