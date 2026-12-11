package project

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

const (
	benchToml  = "[frappe]\nversion = \"16\"\n"
	appPyproj  = "[project]\nname = \"my_app\"\n\n[tool.weg]\nfrappe = \"16\"\n"
	plainPyprj = "[project]\nname = \"frappe\"\n\n[tool.ruff]\nline-length = 99\n"
	siteToml   = "[site]\nurl = \"https://example.com\"\n"
)

// tree builds files under a fresh physical temp dir and returns it. A
// value starting with "->" makes a symlink to the rest, relative to the
// root when it does not start with "/" or "..".
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		switch {
		case name[len(name)-1] == '/':
			if err := os.MkdirAll(p, 0o750); err != nil {
				t.Fatal(err)
			}
		case strings.HasPrefix(body, "->"):
			if err := os.Symlink(filepath.Join(root, strings.TrimPrefix(body, "->")), p); err != nil {
				t.Fatal(err)
			}
		default:
			if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

func TestFind(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		start string
		want  []Layout
		// root is relative to the tree; "" expects an error.
		root   string
		layout Layout
		bench  string
		code   string
		msg    string
	}{
		{
			name:  "bench root",
			files: map[string]string{"b/weg.toml": benchToml},
			start: "b", root: "b", layout: Bench, bench: "b",
		},
		{
			name:  "bench deep subdir",
			files: map[string]string{"b/weg.toml": benchToml, "b/apps/x/x/doctype/": ""},
			start: "b/apps/x/x/doctype", root: "b", layout: Bench, bench: "b",
		},
		{
			name:  "app root",
			files: map[string]string{"a/pyproject.toml": appPyproj},
			start: "a", root: "a", layout: App, bench: "a/.weg/bench",
		},
		{
			name:  "app subdir",
			files: map[string]string{"a/pyproject.toml": appPyproj, "a/my_app/doctype/": ""},
			start: "a/my_app/doctype", root: "a", layout: App, bench: "a/.weg/bench",
		},
		{
			name: "pyproject without tool.weg under a bench",
			files: map[string]string{
				"b/weg.toml":                   benchToml,
				"b/apps/frappe/pyproject.toml": plainPyprj,
				"b/apps/frappe/frappe/":        "",
			},
			start: "b/apps/frappe/frappe", root: "b", layout: Bench, bench: "b",
		},
		{
			name:  "export root",
			files: map[string]string{"e/.weg/site.toml": siteToml},
			start: "e", want: []Layout{Export}, root: "e", layout: Export,
		},
		{
			name:  "export subdir",
			files: map[string]string{"e/.weg/site.toml": siteToml, "e/custom/doctype/": ""},
			start: "e/custom/doctype", want: []Layout{Export}, root: "e", layout: Export,
		},
		{
			name:  "export unseen by local wants",
			files: map[string]string{"e/.weg/site.toml": siteToml},
			start: "e", code: errs.CodeNoProject, msg: "; run weg init",
		},
		{
			name: "export in bench local wants give the bench",
			files: map[string]string{
				"b/weg.toml":            benchToml,
				"b/exp/.weg/site.toml":  siteToml,
				"b/exp/custom/doctype/": "",
			},
			start: "b/exp/custom/doctype", root: "b", layout: Bench, bench: "b",
		},
		{
			name: "export in bench Export gives the export",
			files: map[string]string{
				"b/weg.toml":            benchToml,
				"b/exp/.weg/site.toml":  siteToml,
				"b/exp/custom/doctype/": "",
			},
			start: "b/exp/custom/doctype", want: []Layout{Export}, root: "b/exp", layout: Export,
		},
		{
			name: "export in bench every layout gives the nearest",
			files: map[string]string{
				"b/weg.toml":           benchToml,
				"b/exp/.weg/site.toml": siteToml,
			},
			start: "b/exp", want: []Layout{Bench, App, Export}, root: "b/exp", layout: Export,
		},
		{
			name: "bench nested in a bench",
			files: map[string]string{
				"outer/weg.toml":       benchToml,
				"outer/inner/weg.toml": benchToml,
				"outer/inner/sites/a/": "",
			},
			start: "outer/inner/sites/a", root: "outer/inner", layout: Bench, bench: "outer/inner",
		},
		{
			name: "app inside a bench's apps",
			files: map[string]string{
				"b/weg.toml":                   benchToml,
				"b/apps/my_app/pyproject.toml": appPyproj,
				"b/apps/my_app/my_app/":        "",
			},
			start: "b/apps/my_app/my_app", root: "b/apps/my_app", layout: App, bench: "b/apps/my_app/.weg/bench",
		},
		{
			name:  "ambiguous",
			files: map[string]string{"x/weg.toml": benchToml, "x/pyproject.toml": appPyproj, "x/sub/": ""},
			start: "x/sub", code: errs.CodeAmbiguousProject,
			msg: "/x has both weg.toml and [tool.weg] in pyproject.toml; keep one",
		},
		{
			name: "ambiguous with every layout wanted",
			files: map[string]string{
				"x/weg.toml": benchToml, "x/pyproject.toml": appPyproj, "x/.weg/site.toml": siteToml,
			},
			start: "x", want: []Layout{Bench, App, Export}, code: errs.CodeAmbiguousProject,
			msg: "/x has weg.toml, [tool.weg] in pyproject.toml and .weg/site.toml; keep one",
		},
		{
			name:  "none",
			files: map[string]string{"empty/sub/": ""},
			start: "empty/sub", code: errs.CodeNoProject,
			msg: "no weg project at or above {root}/empty/sub; run weg init",
		},
		{
			name:  "none for an export",
			files: map[string]string{"b/weg.toml": benchToml},
			start: "b", want: []Layout{Export}, code: errs.CodeNoProject,
			msg: "no remote export (.weg/site.toml) at or above {root}/b; clone one with weg remote clone",
		},
		{
			name: "symlinked directory from outside into a bench subdir",
			files: map[string]string{
				"b/weg.toml":   benchToml,
				"b/apps/x/x/":  "",
				"outside/link": "->b/apps/x/x",
			},
			start: "outside/link", root: "b", layout: Bench, bench: "b",
		},
		{
			name: "symlink inside a bench pointing outside",
			files: map[string]string{
				"b/weg.toml":     benchToml,
				"b/ext":          "->elsewhere/dir",
				"elsewhere/dir/": "",
			},
			start: "b/ext", code: errs.CodeNoProject, msg: "; run weg init",
		},
		{
			name: "symlinked weg.toml",
			files: map[string]string{
				"shared/weg.toml": benchToml,
				"b/weg.toml":      "->shared/weg.toml",
				"b/sites/":        "",
			},
			start: "b/sites", root: "b", layout: Bench, bench: "b",
		},
		{
			name:  "weg.toml that is a directory is no marker",
			files: map[string]string{"b/weg.toml/": "", "b/sub/": ""},
			start: "b/sub", code: errs.CodeNoProject, msg: "; run weg init",
		},
		{
			name:  "start is a file",
			files: map[string]string{"b/weg.toml": benchToml, "b/apps/x/hooks.py": "app_name = 'x'\n"},
			start: "b/apps/x/hooks.py", root: "b", layout: Bench, bench: "b",
		},
		{
			name:  "unparsable pyproject",
			files: map[string]string{"a/pyproject.toml": "[tool.weg\n"},
			start: "a", code: errs.CodeConfig, msg: "cannot parse {root}/a/pyproject.toml",
		},
		{
			name:  "unparsable pyproject is not read for an export",
			files: map[string]string{"e/.weg/site.toml": siteToml, "e/pyproject.toml": "[tool.weg\n"},
			start: "e", want: []Layout{Export}, root: "e", layout: Export,
		},
		{
			name:  "missing start",
			files: map[string]string{"b/weg.toml": benchToml},
			start: "b/gone", code: errs.CodeUsage, msg: "cannot use {root}/b/gone",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := tree(t, tt.files)
			got, err := Find(filepath.Join(dir, tt.start), tt.want...)
			if tt.code != "" {
				checkErr(t, err, tt.code, strings.ReplaceAll(tt.msg, "{root}", dir))
				return
			}
			if err != nil {
				t.Fatalf("Find: %v", err)
			}
			want := Project{
				Root:   filepath.Join(dir, tt.root),
				Layout: tt.layout,
				Config: filepath.Join(dir, tt.root, tt.layout.config()),
			}
			if tt.bench != "" {
				want.BenchDir = filepath.Join(dir, tt.bench)
			}
			if got != want {
				t.Errorf("Find =\n %+v\nwant\n %+v", got, want)
			}
		})
	}
}

func checkErr(t *testing.T, err error, code, msg string) {
	t.Helper()
	var e *errs.Error
	if !errors.As(err, &e) {
		t.Fatalf("err = %v, want an *errs.Error with code %q", err, code)
	}
	wantExit := errs.ExitUsage
	if code == errs.CodeConfig {
		wantExit = errs.ExitFailure
	}
	if e.Code != code || errs.ExitCode(err) != wantExit {
		t.Errorf("code/exit = %q/%d, want %q/%d", e.Code, errs.ExitCode(err), code, wantExit)
	}
	if !strings.Contains(err.Error(), msg) {
		t.Errorf("message = %q, want it to contain %q", err.Error(), msg)
	}
}

func TestFindUnreadablePyproject(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file without read permission")
	}
	dir := tree(t, map[string]string{"a/pyproject.toml": appPyproj})
	file := filepath.Join(dir, "a", "pyproject.toml")
	if err := os.Chmod(file, 0o000); err != nil {
		t.Fatal(err)
	}
	_, err := Find(filepath.Join(dir, "a"))
	checkErr(t, err, errs.CodeConfig, "cannot read "+file)
	if !errors.Is(err, os.ErrPermission) {
		t.Errorf("err = %v, want it to wrap the permission error", err)
	}
}

func TestFindRelFrom(t *testing.T) {
	dir := tree(t, map[string]string{
		"b/weg.toml":   benchToml,
		"b/apps/x/x/":  "",
		"outside/link": "->b/apps/x",
	})
	p, err := Find(filepath.Join(dir, "b", "apps"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ from, want string }{
		{"b", "."},
		{"b/apps/x/x", "../../.."},
		{"outside/link", "../.."},
	} {
		got, err := p.RelFrom(filepath.Join(dir, tt.from))
		if err != nil || got != tt.want {
			t.Errorf("RelFrom(%s) = %q, %v; want %q", tt.from, got, err, tt.want)
		}
	}
	if _, err := p.RelFrom(filepath.Join(dir, "gone")); err == nil {
		t.Error("RelFrom of a missing directory succeeded")
	}
}

func TestFindProjectJSON(t *testing.T) {
	tests := []struct {
		name string
		p    Project
		want string
	}{
		{
			"bench",
			Project{Root: "/w/b", Layout: Bench, Config: "/w/b/weg.toml", BenchDir: "/w/b"},
			`{"root":"/w/b","layout":"bench","config":"/w/b/weg.toml","bench_dir":"/w/b"}`,
		},
		{
			"app",
			Project{Root: "/w/a", Layout: App, Config: "/w/a/pyproject.toml", BenchDir: "/w/a/.weg/bench"},
			`{"root":"/w/a","layout":"app","config":"/w/a/pyproject.toml","bench_dir":"/w/a/.weg/bench"}`,
		},
		{
			"export",
			Project{Root: "/w/e", Layout: Export, Config: "/w/e/.weg/site.toml"},
			`{"root":"/w/e","layout":"export","config":"/w/e/.weg/site.toml"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.p)
			if err != nil || string(got) != tt.want {
				t.Errorf("json = %s, %v; want %s", got, err, tt.want)
			}
		})
	}
}

func TestLayoutString(t *testing.T) {
	for l, want := range map[Layout]string{Bench: "bench", App: "app", Export: "export", Layout(9): "unknown"} {
		if got := l.String(); got != want {
			t.Errorf("Layout(%d).String() = %q, want %q", int(l), got, want)
		}
	}
}

func TestFindOldLayout(t *testing.T) {
	for _, marker := range []string{".weg/weg.toml", ".weg/apps/", ".weg/sites/", ".weg/devbox.json"} {
		for name, files := range map[string]map[string]string{
			"with [tool.weg]":    {"a/pyproject.toml": appPyproj, "a/" + marker: benchToml},
			"without [tool.weg]": {"a/pyproject.toml": plainPyprj, "a/" + marker: benchToml},
			"without pyproject":  {"a/" + marker: benchToml, "a/sub/": ""},
		} {
			t.Run(marker+" "+name, func(t *testing.T) {
				dir := tree(t, files)
				root := filepath.Join(dir, "a")
				for _, start := range []string{root, filepath.Join(root, ".weg")} {
					_, err := Find(start)
					checkErr(t, err, errs.CodeOldLayout, OldLayoutMessage(root))
				}
				if _, err := Find(root, App); errs.ToPayload(err).Code != errs.CodeOldLayout {
					t.Errorf("Find(App) = %v, want old_layout", err)
				}
			})
		}
	}
}

func TestOldLayoutMessage(t *testing.T) {
	want := "/w/a/.weg holds a bench made by an older weg, with its files directly in .weg/. " +
		"This weg keeps the bench in .weg/bench and does not convert it. Run `weg init` in /w/a to " +
		"re-initialise: it moves the old .weg to .weg/old/ and builds a new bench. Kept: the app's code and " +
		"git history, pyproject.toml (its [tool.weg] is rewritten after you see the diff) and everything " +
		"under .weg/old/. The old sites and their databases are not carried over; stop the old bench first."
	if got := OldLayoutMessage("/w/a"); got != want {
		t.Errorf("OldLayoutMessage =\n%s\nwant\n%s", got, want)
	}
}

func TestFindIgnoresWhatIsNotAnOldBench(t *testing.T) {
	tests := []struct {
		name   string
		files  map[string]string
		want   []Layout
		layout Layout
	}{
		{
			name: "a bench layout's .weg",
			files: map[string]string{
				"a/weg.toml": benchToml, "a/.weg/state.json": "{}", "a/.weg/run/": "",
				"a/.weg/backups/": "", "a/.weg/.gitignore": "/state.json\n",
			},
			layout: Bench,
		},
		{
			name: "an app layout's .weg with its bench",
			files: map[string]string{
				"a/pyproject.toml": appPyproj, "a/.weg/bench/apps/": "", "a/.weg/state.json": "{}",
				"a/.weg/run/": "", "a/.weg/backups/": "",
			},
			layout: App,
		},
		{
			name: "an old marker next to .weg/bench",
			files: map[string]string{
				"a/pyproject.toml": appPyproj, "a/.weg/bench/": "", "a/.weg/apps/": "", "a/.weg/weg.toml": benchToml,
			},
			layout: App,
		},
		{
			name: "markers of the wrong kind",
			files: map[string]string{
				"a/weg.toml": benchToml, "a/.weg/apps": "x", "a/.weg/sites": "x", "a/.weg/weg.toml/": "",
				"a/.weg/devbox.json/": "",
			},
			layout: Bench,
		},
		{
			name:  "an export",
			files: map[string]string{"a/.weg/site.toml": siteToml, "a/.weg/tmp/versions/": "", "a/.weg/.gitignore": ""},
			want:  []Layout{Export}, layout: Export,
		},
		{
			name:  "an export with an old bench beside it, which remote commands do not use",
			files: map[string]string{"a/.weg/site.toml": siteToml, "a/.weg/apps/": "", "a/.weg/weg.toml": benchToml},
			want:  []Layout{Export}, layout: Export,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := tree(t, tt.files)
			got, err := Find(filepath.Join(dir, "a"), tt.want...)
			if err != nil {
				t.Fatalf("Find: %v", err)
			}
			if got.Layout != tt.layout || got.Root != filepath.Join(dir, "a") {
				t.Errorf("Find = %+v, want %s at a", got, tt.layout)
			}
			if old, err := OldLayout(filepath.Join(dir, "a")); err != nil || (old && tt.layout != Export) {
				t.Errorf("OldLayout = %v, %v", old, err)
			}
		})
	}
}

func TestOldLayoutOfADirectoryWithoutWeg(t *testing.T) {
	dir := tree(t, map[string]string{"a/.weg": "a file, not a directory", "b/": ""})
	for _, d := range []string{"a", "b"} {
		if old, err := OldLayout(filepath.Join(dir, d)); err != nil || old {
			t.Errorf("OldLayout(%s) = %v, %v; want false", d, old, err)
		}
	}
}

// Inside the old bench, its own weg.toml is not taken for a bench layout.
func TestFindOldLayoutFromInsideTheOldBench(t *testing.T) {
	dir := tree(t, map[string]string{
		"a/pyproject.toml":                          appPyproj,
		"a/.weg/weg.toml":                           benchToml,
		"a/.weg/apps/frappe/pyproject.toml":         plainPyprj,
		"a/.weg/sites/a.localhost/site_config.json": "{}",
	})
	root := filepath.Join(dir, "a")
	for _, start := range []string{".weg/apps/frappe", ".weg/sites/a.localhost"} {
		_, err := Find(filepath.Join(root, start))
		checkErr(t, err, errs.CodeOldLayout, OldLayoutMessage(root))
	}
}
