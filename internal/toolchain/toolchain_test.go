package toolchain

import (
	"encoding/hex"
	"go/ast"
	"go/parser"
	"go/token"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestPrefix(t *testing.T) {
	tests := []struct {
		name    string
		vars    map[string]string
		want    string
		wantErr bool
	}{
		{name: "xdg", vars: map[string]string{"XDG_DATA_HOME": "/x/data", "HOME": "/h"}, want: "/x/data/weg/tools"},
		{name: "home", vars: map[string]string{"HOME": "/h"}, want: "/h/.local/share/weg/tools"},
		{
			name: "relative xdg is unset", vars: map[string]string{"XDG_DATA_HOME": "data", "HOME": "/h"},
			want: "/h/.local/share/weg/tools",
		},
		{name: "neither", vars: map[string]string{}, wantErr: true},
		{name: "relative home", vars: map[string]string{"HOME": "h"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			getenv := func(k string) string { return tt.vars[k] }
			got, err := Prefix(getenv)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Fatalf("Prefix = %q, %v; want %q, error %v", got, err, tt.want, tt.wantErr)
			}
			if bin, _ := BinDir(getenv); !tt.wantErr && bin != filepath.Join(tt.want, "bin") {
				t.Errorf("BinDir = %q, want Prefix/bin", bin)
			}
		})
	}
}

func TestDefaultEnv(t *testing.T) {
	e := DefaultEnv()
	if e.Getenv == nil || e.LookPath == nil || e.Stat == nil || e.HTTP == nil || e.HTTP.Timeout == 0 {
		t.Errorf("DefaultEnv left a part unset: %+v", e)
	}
	if e.GOOS != runtime.GOOS || e.GOARCH != runtime.GOARCH {
		t.Errorf("DefaultEnv platform = %s/%s, want %s/%s", e.GOOS, e.GOARCH, runtime.GOOS, runtime.GOARCH)
	}
}

// uvTargets are the uv release target triples for each pinned platform.
var uvTargets = map[string]string{
	"linux/amd64":  "x86_64-unknown-linux-gnu",
	"linux/arm64":  "aarch64-unknown-linux-gnu",
	"darwin/amd64": "x86_64-apple-darwin",
	"darwin/arm64": "aarch64-apple-darwin",
}

func TestEmbeddedPins(t *testing.T) {
	for _, tool := range []Tool{Devbox, UV} {
		p, ok := pins[tool]
		if !ok || p.Version == "" {
			t.Fatalf("pins.json has no version for %s", tool)
		}
		if len(p.Assets) != len(uvTargets) {
			t.Errorf("%s pins %d platforms, want %d", tool, len(p.Assets), len(uvTargets))
		}
		for platform, target := range uvTargets {
			a, ok := p.Assets[platform]
			if !ok {
				t.Errorf("%s has no asset for %s", tool, platform)
				continue
			}
			checkAsset(t, tool, p.Version, platform, target, a)
		}
	}
	if _, ok := pins[Nix]; ok {
		t.Error("pins.json pins nix, which weg never installs")
	}
}

func checkAsset(t *testing.T, tool Tool, version, platform, target string, a Asset) {
	t.Helper()
	u, err := url.Parse(a.URL)
	if err != nil || u.Scheme != "https" || !strings.Contains(u.Path, "/"+version+"/") {
		t.Errorf("%s %s URL %q is not an https URL of release %s", tool, platform, a.URL, version)
	}
	if b, err := hex.DecodeString(a.SHA256); err != nil || len(b) != 32 || strings.ToLower(a.SHA256) != a.SHA256 {
		t.Errorf("%s %s sha256 %q is not 64 lowercase hex digits", tool, platform, a.SHA256)
	}
	want := "devbox"
	asset := "devbox_" + version + "_" + strings.ReplaceAll(platform, "/", "_") + ".tar.gz"
	if tool == UV {
		want = "uv-" + target + "/uv"
		asset = "uv-" + target + ".tar.gz"
	}
	if a.Member != want || !strings.HasSuffix(a.URL, "/"+asset) {
		t.Errorf("%s %s = %s member %s, want %s member %s", tool, platform, a.URL, a.Member, asset, want)
	}
}

func TestMustParsePinsPanicsOnBrokenJSON(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("mustParsePins accepted broken JSON")
		}
	}()
	mustParsePins([]byte("{"))
}

func TestHints(t *testing.T) {
	nix := NixHint()
	for _, part := range []string{
		"sh <(curl --proto '=https' --tlsv1.2 -sSfL https://nixos.org/nix/install) --no-daemon",
		"root to create /nix", "shell profile", "weg never runs it",
	} {
		if !strings.Contains(nix, part) {
			t.Errorf("NixHint() lacks %q:\n%s", part, nix)
		}
	}
	tests := map[Tool]string{
		Devbox: "curl -fsSL https://get.jetify.com/devbox | bash",
		UV:     "curl -LsSf https://astral.sh/uv/install.sh | sh",
		Nix:    nix,
	}
	for tool, want := range tests {
		if got := ManualHint(tool); !strings.Contains(got, want) {
			t.Errorf("ManualHint(%s) = %q, want it to contain %q", tool, got, want)
		}
	}
	if got := ManualHint("pip"); got != "" {
		t.Errorf("ManualHint(pip) = %q, want empty", got)
	}
}

// TestNoSudo keeps every way of asking for root out of the package: no
// string literal in its non-test Go files and nothing in pins.json names it.
func TestNoSudo(t *testing.T) {
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, path := range sources {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, perr := parser.ParseFile(fset, path, nil, 0)
		if perr != nil {
			t.Fatal(perr)
		}
		checked++
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			if s, uerr := strconv.Unquote(lit.Value); uerr == nil && strings.Contains(strings.ToLower(s), "sudo") {
				t.Errorf("%s: string literal %q names sudo", fset.Position(lit.Pos()), s)
			}
			return true
		})
	}
	if checked == 0 {
		t.Fatal("no source files checked")
	}
	data, err := os.ReadFile("pins.json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(data)), "sudo") {
		t.Error("pins.json names sudo")
	}
}
