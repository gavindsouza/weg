package wegtoml

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2/unstable"

	"github.com/gavindsouza/weg/internal/errs"
)

var update = flag.Bool("update", false, "rewrite the editor's golden files")

// editCase is one edit on one layout. dropped and added list the comment
// texts and structural lines (header or key line, trailing comment cut)
// that the edit removes or writes; everything else must survive in order.
type editCase struct {
	op      string
	layout  string
	edit    func(*Doc) error
	dropped []string
	added   []string
}

func layoutFile(layout string) string {
	if layout == "pyproject" {
		return pyprojectFile
	}
	return "weg.toml"
}

func editCases() []editCase {
	hrms := AppSettings{URL: "https://github.com/frappe/hrms", Branch: "version-15"}
	newSite := SiteConfig{Name: "new.localhost", Apps: []string{"payments"}, Config: map[string]any{"developer_mode": 1}}
	return []editCase{
		{
			op: "add-app-bench", layout: "weg",
			edit:  func(d *Doc) error { return d.AddApp("hrms", hrms) },
			added: []string{"[apps.hrms]", `url = "https://github.com/frappe/hrms"`, `branch = "version-15"`},
		},
		{
			op: "set-default", layout: "weg",
			edit:    func(d *Doc) error { return d.SetDefaultSite("scratch.localhost") },
			dropped: []string{"default = true"},
			added:   []string{"default = true"},
		},
		{
			op: "set-default", layout: "pyproject",
			edit:    func(d *Doc) error { return d.SetDefaultSite("scratch.localhost") },
			dropped: []string{"default = true"},
			added:   []string{"default = true"},
		},
		{
			op: "set-site-apps", layout: "weg",
			edit:  func(d *Doc) error { return d.SetSiteApps("scratch.localhost", []string{"erpnext", "payments"}) },
			added: []string{`apps = ["erpnext", "payments"]`},
		},
		{
			op: "set-site-apps", layout: "pyproject",
			edit:  func(d *Doc) error { return d.SetSiteApps("scratch.localhost", []string{"payments"}) },
			added: []string{`apps = ["payments"]`},
		},
		{
			op: "add-app", layout: "weg",
			edit:  func(d *Doc) error { return d.AddApp("hrms", hrms) },
			added: []string{"[apps.hrms]", `url = "https://github.com/frappe/hrms"`, `branch = "version-15"`},
		},
		{
			op: "add-app", layout: "pyproject",
			edit:  func(d *Doc) error { return d.AddApp("hrms", hrms) },
			added: []string{"[tool.weg.apps.hrms]", `url = "https://github.com/frappe/hrms"`, `branch = "version-15"`},
		},
		{
			op: "remove-app", layout: "weg",
			edit: func(d *Doc) error { return d.RemoveApp("payments") },
			dropped: []string{
				"# Payments gateway.", "[apps.payments]", `url = "https://github.com/frappe/payments"`,
				`branch = "version-15"`, "# follows frappe",
			},
		},
		{
			op: "remove-app", layout: "pyproject",
			edit: func(d *Doc) error { return d.RemoveApp("payments") },
			dropped: []string{
				"# Payments gateway.", "[tool.weg.apps.payments]",
				`url = "https://github.com/frappe/payments"`,
			},
		},
		{
			op: "set-version", layout: "weg",
			edit:    func(d *Doc) error { return d.SetFrappeVersion("16") },
			dropped: []string{`version = "15"`},
			added:   []string{`version = "16"`},
		},
		{
			op: "set-version", layout: "pyproject",
			edit:  func(d *Doc) error { return d.SetFrappeVersion("16") },
			added: []string{"[tool.weg.frappe]", `version = "16"`},
		},
		{
			op: "add-site", layout: "weg",
			edit: func(d *Doc) error { return d.AddSite(newSite) },
			added: []string{
				"[[sites]]", `name = "new.localhost"`, `apps = ["payments"]`,
				"[sites.config]", "developer_mode = 1",
			},
		},
		{
			op: "add-site", layout: "pyproject",
			edit: func(d *Doc) error { return d.AddSite(newSite) },
			added: []string{
				"[[tool.weg.sites]]", `name = "new.localhost"`, `apps = ["payments"]`,
				"[tool.weg.sites.config]", "developer_mode = 1",
			},
		},
		{
			op: "remove-site", layout: "weg",
			edit: func(d *Doc) error { return d.RemoveSite("shop.localhost") },
			dropped: []string{
				"# The site everyone opens first.", "[[sites]]", `name = "shop.localhost"`, "# the main site",
				`apps = ["erpnext"]`, "default = true", "# Developer settings for shop.", "[sites.config]",
				"developer_mode = 1", "# on while we build",
			},
		},
		{
			op: "remove-site", layout: "pyproject",
			edit: func(d *Doc) error { return d.RemoveSite("shop.localhost") },
			dropped: []string{
				"[[tool.weg.sites]]", `name = "shop.localhost"`, "# the dev site", `apps = ["shop"]`,
				"default = true", "# Developer settings.", "[tool.weg.sites.config]", "developer_mode = 1",
			},
		},
	}
}

func runEdit(t *testing.T, c editCase) (in, out []byte) {
	t.Helper()
	in = read(t, filepath.Join("edit", c.op+"."+c.layout+".in"))
	d, err := Parse(layoutFile(c.layout), in)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.edit(d); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Config(); err != nil {
		t.Fatalf("edited config does not validate: %v", err)
	}
	return in, d.Bytes()
}

func TestEditGolden(t *testing.T) {
	for _, c := range editCases() {
		t.Run(c.op+"."+c.layout, func(t *testing.T) {
			_, out := runEdit(t, c)
			golden := filepath.Join("testdata", "edit", c.op+"."+c.layout+".golden")
			if *update {
				if err := os.WriteFile(golden, out, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(out, want) {
				t.Errorf("output differs from %s:\n--- got\n%s--- want\n%s", golden, out, want)
			}
		})
	}
}

func TestEditPreservesCommentsAndOrder(t *testing.T) {
	for _, c := range editCases() {
		t.Run(c.op+"."+c.layout, func(t *testing.T) {
			in, out := runEdit(t, c)
			inComments, inShape := outline(in)
			outComments, outShape := outline(out)
			drop, dropComments := split(c.dropped)
			add, _ := split(c.added)
			if want := without(t, inComments, dropComments); !slices.Equal(outComments, want) {
				t.Errorf("comments:\n got %q\nwant %q", outComments, want)
			}
			if got, want := without(t, outShape, add), without(t, inShape, drop); !slices.Equal(got, want) {
				t.Errorf("untouched headers and keys:\n got %q\nwant %q", got, want)
			}
		})
	}
}

// split separates structural lines from comment texts.
func split(items []string) (shape, comments []string) {
	for _, item := range items {
		if strings.HasPrefix(item, "#") {
			comments = append(comments, item)
		} else {
			shape = append(shape, item)
		}
	}
	return shape, comments
}

// outline splits a fixture into its comment texts and its header and key
// lines, trailing comments cut, each in file order.
func outline(src []byte) (comments, shape []string) {
	for line := range strings.Lines(string(src)) {
		line = strings.TrimSpace(line)
		code, comment := line, ""
		if i := strings.Index(line, "#"); i >= 0 {
			code, comment = strings.TrimSpace(line[:i]), line[i:]
		}
		if comment != "" {
			comments = append(comments, comment)
		}
		if code != "" {
			shape = append(shape, code)
		}
	}
	return comments, shape
}

// without removes run, which must appear in list as one contiguous run.
func without(t *testing.T, list, run []string) []string {
	t.Helper()
	if len(run) == 0 {
		return list
	}
	for i := 0; i+len(run) <= len(list); i++ {
		if slices.Equal(list[i:i+len(run)], run) {
			return slices.Concat(list[:i], list[i+len(run):])
		}
	}
	t.Fatalf("%q is not a contiguous run in %q", run, list)
	return nil
}

func TestEditSetVersionPlacement(t *testing.T) {
	cases := []struct {
		name, file, in, want string
	}{
		{
			"new table before the first app", "weg.toml",
			"# top\n\n[[sites]]\nname = \"a.localhost\"\n\n# apps\n[apps.frappe]\nbranch = \"version-16\"\n",
			"# top\n\n[[sites]]\nname = \"a.localhost\"\n\n[frappe]\nversion = \"16\"\n\n" +
				"# apps\n[apps.frappe]\nbranch = \"version-16\"\n",
		},
		{
			"new table at the end without apps", "weg.toml",
			"# top\n[services.web]\nport = 8001",
			"# top\n[services.web]\nport = 8001\n\n[frappe]\nversion = \"16\"\n",
		},
		{
			"missing key added last in [frappe]", "weg.toml",
			"[frappe]\ndatabase = \"mariadb\" # db\n# end of frappe\n\n[apps.frappe]\n",
			"[frappe]\ndatabase = \"mariadb\" # db\nversion = \"16\"\n# end of frappe\n\n[apps.frappe]\n",
		},
		{
			"existing key in pyproject", pyprojectFile,
			"[tool.weg.frappe]\nversion = 'v15' # pinned\n",
			"[tool.weg.frappe]\nversion = \"16\" # pinned\n",
		},
		{
			"dotted key keeps its form", "weg.toml",
			"frappe.version = \"15\" # dotted\n",
			"frappe.version = \"16\" # dotted\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, err := Parse(c.file, []byte(c.in))
			if err != nil {
				t.Fatal(err)
			}
			if err := d.SetFrappeVersion("16"); err != nil {
				t.Fatal(err)
			}
			if got := string(d.Bytes()); got != c.want {
				t.Errorf("got\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

func TestEditBlockBoundaries(t *testing.T) {
	cases := []struct {
		name string
		kind unstable.Kind
		path []string
		src  string
		want string
	}{
		{
			"an array element owns its subtables", unstable.ArrayTable,
			[]string{"sites"},
			"[[sites]]\nname = \"a\"\n[sites.config]\nx = 1\n\n# about b\n[[sites]]\nname = \"b\"\n",
			"[[sites]]\nname = \"a\"\n[sites.config]\nx = 1\n",
		},
		{
			"a name prefix is not a child", unstable.Table,
			[]string{"apps", "x"},
			"# about x\n[apps.x]\nurl = \"u\"\n# above xy\n[apps.xy]\nurl = \"v\"\n",
			"# about x\n[apps.x]\nurl = \"u\"\n",
		},
		{
			"the last block keeps its tail", unstable.Table,
			[]string{"apps", "xy"},
			"[apps.x]\nurl = \"u\"\n\n[apps.xy]\nurl = \"v\"\n\n# tail\n",
			"[apps.xy]\nurl = \"v\"\n\n# tail\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, err := Parse("weg.toml", []byte("[frappe]\nversion = \"16\"\n\n"+c.src))
			if err != nil {
				t.Fatal(err)
			}
			i := d.findHeader(c.kind, c.path, 0)
			if got := string(d.src[d.leadStart(i):d.blockEnd(i)]); got != c.want {
				t.Errorf("block = %q, want %q", got, c.want)
			}
		})
	}
}

func TestEditQuotesNames(t *testing.T) {
	d, err := Parse("weg.toml", []byte("[frappe]\nversion = \"16\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.AddApp("my.app x", AppSettings{Path: "../x"}); err != nil {
		t.Fatal(err)
	}
	want := "[frappe]\nversion = \"16\"\n\n[apps.\"my.app x\"]\npath = \"../x\"\n"
	if got := string(d.Bytes()); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if err := d.RemoveApp("my.app x"); err != nil {
		t.Fatal(err)
	}
	if got := string(d.Bytes()); got != "[frappe]\nversion = \"16\"\n" {
		t.Errorf("after remove: %q", got)
	}
}

func TestEditErrors(t *testing.T) {
	weg := string(read(t, filepath.Join("edit", "add-app.weg.in")))
	cases := []struct {
		name, src, want string
		edit            func(*Doc) error
	}{
		{
			"duplicate app", weg, `weg.toml: app "erpnext" is already in [apps]`,
			func(d *Doc) error { return d.AddApp("erpnext", AppSettings{URL: "u"}) },
		},
		{
			"missing app", weg, `weg.toml: app "nope" is not in [apps]`,
			func(d *Doc) error { return d.RemoveApp("nope") },
		},
		{
			"frappe app", weg, "weg.toml: frappe cannot be removed",
			func(d *Doc) error { return d.RemoveApp("frappe") },
		},
		{
			"app in use", weg, `weg.toml: app "erpnext" is installed on site "shop.localhost"`,
			func(d *Doc) error { return d.RemoveApp("erpnext") },
		},
		{
			"duplicate site", weg, `weg.toml: site "scratch.localhost" is already in [[sites]]`,
			func(d *Doc) error { return d.AddSite(SiteConfig{Name: "scratch.localhost"}) },
		},
		{
			"missing site", weg, `weg.toml: site "nope" is not in [[sites]]`,
			func(d *Doc) error { return d.RemoveSite("nope") },
		},
		{
			"site lists an unknown app", weg, `sites[2].apps: "nope" is not in [apps]`,
			func(d *Doc) error { return d.AddSite(SiteConfig{Name: "n.localhost", Apps: []string{"nope"}}) },
		},
		{
			"app without url or path", weg, "apps.bare: needs a url or a path",
			func(d *Doc) error { return d.AddApp("bare", AppSettings{}) },
		},
		{
			"version 14", weg, "weg.toml: frappe.version: Frappe v14 is not supported",
			func(d *Doc) error { return d.SetFrappeVersion("14") },
		},
		{
			"inline apps table", "[frappe]\nversion = \"16\"\n[apps]\nx = { url = \"u\" }\n",
			"weg.toml: x is written as an inline table; edit it by hand",
			func(d *Doc) error { return d.RemoveApp("x") },
		},
		{
			"dotted app key", "apps.x.url = \"u\"\n[frappe]\nversion = \"16\"\n",
			"weg.toml: x is written as an inline table; edit it by hand",
			func(d *Doc) error { return d.RemoveApp("x") },
		},
		{
			"add next to inline apps", "apps = { x = { url = \"u\" } }\n[frappe]\nversion = \"16\"\n",
			"weg.toml: y is written as an inline table; edit it by hand",
			func(d *Doc) error { return d.AddApp("y", AppSettings{URL: "v"}) },
		},
		{
			"inline sites", "sites = [{ name = \"a\" }]\n[frappe]\nversion = \"16\"\n",
			"weg.toml: a is written as an inline table; edit it by hand",
			func(d *Doc) error { return d.RemoveSite("a") },
		},
		{
			"inline frappe", "frappe = { database = \"mariadb\" }\n",
			"weg.toml: frappe is written as an inline table; edit it by hand",
			func(d *Doc) error { return d.SetFrappeVersion("16") },
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, err := Parse("weg.toml", []byte(c.src))
			if err != nil {
				t.Fatal(err)
			}
			before, cfg := d.Bytes(), d.cfg
			wantConfigError(t, c.edit(d), c.want)
			if !bytes.Equal(d.Bytes(), before) || !sameConfig(t, d.cfg, cfg) {
				t.Errorf("a refused edit changed the document:\n%s", d.Bytes())
			}
		})
	}
}

func TestEditRefusesUnexpectedResult(t *testing.T) {
	d, err := Parse("weg.toml", read(t, filepath.Join("edit", "add-app.weg.in")))
	if err != nil {
		t.Fatal(err)
	}
	before := d.Bytes()
	want := d.cloneConfig()
	want.Frappe.Database = "postgres"
	// The bytes gain an app while the expected config changes the database.
	src := insertBlock(d.src, len(d.src), "[apps.hrms]\nurl = \"u\"\n")
	err = d.apply(src, want)
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeConfig || !strings.Contains(e.Message, "change more than asked") {
		t.Fatalf("error = %v, want a config failure", err)
	}
	if !bytes.Equal(d.Bytes(), before) {
		t.Error("a refused splice changed the document")
	}
}

func sameConfig(t *testing.T, a, b Config) bool {
	t.Helper()
	x, err := Encode(a)
	if err != nil {
		t.Fatal(err)
	}
	y, err := Encode(b)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Equal(x, y)
}

func TestEditOpenSaveKeepsMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "weg.toml")
	if err := os.WriteFile(path, []byte("# keep\n[frappe]\nversion = \"15\" # pinned\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.SetFrappeVersion("v16"); err != nil {
		t.Fatal(err)
	}
	if err = d.Save(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := "# keep\n[frappe]\nversion = \"v16\" # pinned\n"; string(got) != want {
		t.Errorf("saved %q, want %q", got, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
	cfg, err := Load(path)
	if err != nil || cfg.Frappe.Version != "v16" {
		t.Errorf("Load = %+v, %v", cfg.Frappe, err)
	}
}

func TestEditOpenMissingFile(t *testing.T) {
	_, err := Open(filepath.Join(t.TempDir(), "weg.toml"))
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeConfig {
		t.Fatalf("error = %v, want a config error", err)
	}
}

// A file that still carries the legacy [bench] table keeps its bytes when
// the editor changes something else.
func TestEditKeepsLegacyBenchTable(t *testing.T) {
	in := read(t, filepath.Join("edit", "add-app-bench.weg.in"))
	d, err := Parse("weg.toml", in)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.AddApp("hrms", AppSettings{URL: "https://github.com/frappe/hrms"}); err != nil {
		t.Fatal(err)
	}
	const block = "[bench]\nname = \"shop\" # legacy\n\n[bench.env]\nA = \"b\"\n"
	if !bytes.Contains(d.Bytes(), []byte(block)) {
		t.Errorf("the [bench] bytes changed:\n%s", d.Bytes())
	}
}

func TestEditSetDefaultSite(t *testing.T) {
	in := read(t, filepath.Join("edit", "set-default.weg.in"))
	d, err := Parse("weg.toml", in)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.SetDefaultSite("nope.localhost"); err == nil || !strings.Contains(err.Error(), "not in [[sites]]") {
		t.Errorf("missing site error = %v", err)
	}
	if err = d.SetDefaultSite("shop.localhost"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(d.Bytes(), in) {
		t.Errorf("setting the current default changed the file:\n%s", d.Bytes())
	}
	if err = d.SetDefaultSite("scratch.localhost"); err != nil {
		t.Fatal(err)
	}
	cfg, err := d.Config()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Sites[0].DefaultSite || !cfg.Sites[1].DefaultSite {
		t.Errorf("defaults = %v %v, want false true", cfg.Sites[0].DefaultSite, cfg.Sites[1].DefaultSite)
	}
	// A false default is flipped in place.
	const flip = "[frappe]\nversion = \"15\"\n\n[[sites]]\nname = \"a\"\n%s\n[[sites]]\nname = \"b\"\n%s"
	d, err = Parse("weg.toml", fmt.Appendf(nil, flip, "default = true\n", "default = false\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err = d.SetDefaultSite("b"); err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf(flip, "", "default = true\n"); string(d.Bytes()) != want {
		t.Errorf("got:\n%s\nwant:\n%s", d.Bytes(), want)
	}
}

func TestEditSetSiteApps(t *testing.T) {
	in := read(t, filepath.Join("edit", "set-site-apps.weg.in"))
	d, err := Parse("weg.toml", in)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.SetSiteApps("nope.localhost", nil); err == nil {
		t.Error("missing site: want an error")
	}
	if err = d.SetSiteApps("shop.localhost", []string{"erpnext", "payments"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(d.Bytes()), `apps = ["erpnext", "payments"]`) {
		t.Errorf("apps not replaced:\n%s", d.Bytes())
	}
	if err = d.SetSiteApps("shop.localhost", nil); err != nil {
		t.Fatal(err)
	}
	cfg, err := d.Config()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Sites[0].Apps) != 0 {
		t.Errorf("apps = %v, want none", cfg.Sites[0].Apps)
	}
}
