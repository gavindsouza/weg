package wegtoml

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

func read(t *testing.T, name string) []byte {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func wantConfigError(t *testing.T, err error, contains string) {
	t.Helper()
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeConfig {
		t.Fatalf("error = %v, want an errs config error", err)
	}
	if !strings.Contains(e.Message, contains) {
		t.Fatalf("message = %q, want it to contain %q", e.Message, contains)
	}
}

func TestDecodeBenchLayout(t *testing.T) {
	cfg, err := Decode("weg.toml", read(t, "bench.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Frappe.Version != "16" || cfg.Frappe.Database != "mariadb" {
		t.Errorf("frappe = %+v", cfg.Frappe)
	}
	if got := cfg.Apps["erpnext"].URL; got != "https://github.com/frappe/erpnext" {
		t.Errorf("erpnext url = %q", got)
	}
	if got := cfg.Apps["mine"].Path; got != "../mine" {
		t.Errorf("mine path = %q", got)
	}
	if len(cfg.Sites) != 2 || !cfg.Sites[0].DefaultSite || cfg.Sites[0].Domains[0] != "dev.example.test" {
		t.Errorf("sites = %+v", cfg.Sites)
	}
	if cfg.Sites[0].Config["developer_mode"] != int64(1) {
		t.Errorf("site config = %v", cfg.Sites[0].Config)
	}
	if cfg.Services.Redis.CachePort != 13000 || cfg.Services.Workers["long"] != 2 {
		t.Errorf("services = %+v", cfg.Services)
	}
	if dm := cfg.Services.Web.DeveloperMode; dm == nil || *dm {
		t.Errorf("developer_mode = %v, want explicit false", dm)
	}
	if err := Validate(cfg); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

func TestDecodeAppLayout(t *testing.T) {
	cfg, err := Decode("/some/app/pyproject.toml", read(t, "pyproject.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Frappe.Version != "15" {
		t.Errorf("frappe = %+v", cfg.Frappe)
	}
	if cfg.Apps["mine"].Path != "." {
		t.Errorf("apps = %+v", cfg.Apps)
	}
	if len(cfg.Sites) != 1 || cfg.Sites[0].Name != "mine.localhost" {
		t.Errorf("sites = %+v", cfg.Sites)
	}
	if err := Validate(cfg); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

func TestDecodePyprojectWithoutWeg(t *testing.T) {
	cfg, err := Decode("pyproject.toml", []byte("[project]\nname = \"x\"\n\n[tool.black]\nanything = 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg, Config{}) {
		t.Errorf("cfg = %+v, want zero", cfg)
	}
}

// Carry-over from phase 9: weg init, weg convert and the new-app template
// write a top-level [bench] table, and every reader accepts it through the
// one rule in legacyKey.
func TestLegacyBenchTableAccepted(t *testing.T) {
	tests := []struct{ name, file, src string }{
		{"weg.toml", "weg.toml", "[bench]\nname = \"x\"\n\n[bench.env]\nA = \"b\"\n\n[frappe]\nversion = \"15\"\n"},
		{"pyproject", "pyproject.toml", "[tool.weg.bench]\nname = \"x\"\n\n[tool.weg.frappe]\nversion = \"15\"\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tt.file)
			if err := os.WriteFile(path, []byte(tt.src), 0o644); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Frappe.Version != "15" {
				t.Errorf("version = %q, want 15", cfg.Frappe.Version)
			}
			d, err := Open(path)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if _, err := d.Config(); err != nil {
				t.Errorf("Config: %v", err)
			}
		})
	}
}

func TestUnknownKeys(t *testing.T) {
	tests := []struct {
		name, file, src, want string
	}{
		{"bench top level", "weg.toml", "version = \"1\"\n", "weg.toml: unknown key version"},
		{"benchx table", "weg.toml", "[benchx]\nname = \"x\"\n", "unknown key benchx"},
		{"frappe benchx", "weg.toml", "[frappe]\nbenchx = \"x\"\n", "unknown key frappe.benchx"},
		{"pyproject benchx", "pyproject.toml", "[tool.weg.benchx]\nname = \"x\"\n", "unknown key tool.weg.benchx"},
		{"bench env", "weg.toml", "[env]\nA = \"b\"\n", "unknown key env"},
		{"bench frappe", "weg.toml", "[frappe]\nvrsion = \"15\"\n", "unknown key frappe.vrsion"},
		{"typo in apps", "weg.toml", "[apps.erpnext]\nurl = \"u\"\nbranc = \"b\"\n", "unknown key apps.erpnext.branc"},
		{"typo in services", "weg.toml", "[services.redis]\ncache_prot = 1\n", "unknown key services.redis.cache_prot"},
		{
			"app layout", "pyproject.toml", "[tool.weg.frappe]\nflavour = \"x\"\n",
			"pyproject.toml: unknown key tool.weg.frappe.flavour",
		},
		{
			"typo in app layout apps", "pyproject.toml", "[tool.weg.apps.mine]\npaht = \".\"\n",
			"unknown key tool.weg.apps.mine.paht",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode(tc.file, []byte(tc.src))
			wantConfigError(t, err, tc.want)
		})
	}
}

func TestParseErrorHasPosition(t *testing.T) {
	_, err := Decode("weg.toml", []byte("[frappe]\nversion = \n"))
	wantConfigError(t, err, "line 2, column")
}

func TestValidate(t *testing.T) {
	apps := map[string]AppSettings{"erpnext": {URL: "u"}}
	site := func(name string, def bool, apps ...string) SiteConfig {
		return SiteConfig{Name: name, DefaultSite: def, Apps: apps}
	}
	cfg := func(version string, apps map[string]AppSettings, sites ...SiteConfig) Config {
		return Config{Frappe: FrappeSettings{Version: version}, Apps: apps, Sites: sites}
	}
	tests := []struct {
		name string
		cfg  Config
		want string // empty means valid
	}{
		{"major", cfg("16", nil), ""},
		{"prefixed branch", cfg("version-16", nil), ""},
		{"develop", cfg("develop", nil), ""},
		{"unsupported", cfg("14", nil), "frappe.version"},
		{"missing version", Config{}, "frappe.version"},
		{"frappe needs no url", cfg("15", map[string]AppSettings{"frappe": {}}), ""},
		{"app without url or path", cfg("15", map[string]AppSettings{"x": {Branch: "b"}}), "apps.x"},
		{"empty site name", cfg("15", nil, site("", false)), "sites[0].name"},
		{"duplicate site", cfg("15", nil, site("a", false), site("a", false)), "sites[1].name"},
		{"two defaults", cfg("15", nil, site("a", true), site("b", true)), "sites[1].default"},
		{"unknown app", cfg("15", apps, site("a", false, "hrms")), "sites[0].apps"},
		{"known apps", cfg("15", apps, site("a", false, "frappe", "erpnext")), ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.cfg)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("Validate: %v", err)
				}
				return
			}
			wantConfigError(t, err, tc.want)
		})
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "weg.toml")
	if err := os.WriteFile(good, read(t, "bench.toml"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(good); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "pyproject.toml")
	if err := os.WriteFile(bad, []byte("[tool.weg.frappe]\nversion = \"14\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Load(bad)
	wantConfigError(t, err, "frappe.version")
	_, err = Load(filepath.Join(dir, "missing.toml"))
	wantConfigError(t, err, "missing.toml")
}

func TestEncodeRoundTrip(t *testing.T) {
	want, err := Decode("weg.toml", read(t, "bench.toml"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := Encode(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode("weg.toml", out)
	if err != nil {
		t.Fatalf("decode of encoded output: %v\n%s", err, out)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip changed the config\n got: %+v\nwant: %+v\n%s", got, want, out)
	}
}

func TestLoadSitesIgnoresOtherTables(t *testing.T) {
	tests := []struct{ file, src string }{
		{"weg.toml", "[bench]\nname = \"b\"\n\n[[sites]]\nname = \"a.localhost\"\ndefault = true\n"},
		{"pyproject.toml", "[tool.weg.bench]\nname = \"b\"\n\n[[tool.weg.sites]]\nname = \"a.localhost\"\ndefault = true\n"},
	}
	for _, tc := range tests {
		t.Run(tc.file, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tc.file)
			if err := os.WriteFile(path, []byte(tc.src), 0o600); err != nil {
				t.Fatal(err)
			}
			sites, err := LoadSites(path)
			if err != nil {
				t.Fatal(err)
			}
			want := []SiteConfig{{Name: "a.localhost", DefaultSite: true}}
			if !reflect.DeepEqual(sites, want) {
				t.Errorf("sites = %+v, want %+v", sites, want)
			}
		})
	}
}

func TestLoadSitesRejectsTypoInEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "weg.toml")
	src := "[bench]\nname = \"b\"\n\n[[sites]]\nname = \"a\"\ndefault_site = true\n"
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := LoadSites(path)
	wantConfigError(t, err, "weg.toml: unknown key sites.default_site")
}

func TestAppOrderFollowsTheFile(t *testing.T) {
	dir := t.TempDir()
	inline := filepath.Join(dir, "weg.toml")
	src := "[bench]\nname = \"b\"\n\n[apps.zeta]\nurl = \"u\"\n\n[apps.alpha]\nurl = \"u\"\n\n[apps.frappe]\n"
	if err := os.WriteFile(inline, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	// Apps written with dotted keys under [apps] have no key of their own,
	// only their fields'; an inline table has one.
	dotted := filepath.Join(dir, "dotted.toml")
	src = "[apps]\nerpnext.url = \"u\"\nerpnext.branch = \"version-15\"\n" +
		"hrms = { url = \"v\" }\n\n[[sites]]\nname = \"a\"\n"
	if err := os.WriteFile(dotted, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path string
		want []string
	}{
		{filepath.Join("testdata", "bench.toml"), []string{"frappe", "erpnext", "mine"}},
		{filepath.Join("testdata", "pyproject.toml"), []string{"mine"}},
		{inline, []string{"zeta", "alpha", "frappe"}},
		{dotted, []string{"erpnext", "hrms"}},
	} {
		got, err := AppOrder(tc.path)
		if err != nil {
			t.Fatalf("%s: %v", tc.path, err)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: AppOrder = %v, want %v", tc.path, got, tc.want)
		}
	}
	_, err := AppOrder(filepath.Join(dir, "missing.toml"))
	wantConfigError(t, err, "missing.toml")
}

// In an app layout the project's own app needs no [apps] table: a site may
// name it by the module of [project] name, and editing such a file works.
func TestAppLayoutSitesMayNameTheProjectApp(t *testing.T) {
	src := "[project]\nname = \"My-App\"\n\n[tool.weg.frappe]\nversion = \"16\"\n\n" +
		"[[tool.weg.sites]]\nname = \"a.localhost\"\napps = [\"my_app\"]\n"
	cfg, err := Decode("pyproject.toml", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ProjectApp() != "my_app" {
		t.Errorf("ProjectApp = %q, want my_app", cfg.ProjectApp())
	}
	if err = Validate(cfg); err != nil {
		t.Errorf("Validate: %v", err)
	}
	doc, err := Parse("pyproject.toml", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if err = doc.AddSite(SiteConfig{Name: "b.localhost", Apps: []string{"my_app"}}); err != nil {
		t.Errorf("AddSite: %v", err)
	}

	// weg.toml has no own app, nor has a pyproject without [tool.weg].
	for name, src := range map[string]string{
		"weg.toml":       "[project]\nname = \"my_app\"\n\n[frappe]\nversion = \"16\"\n",
		"pyproject.toml": "[project]\nname = \"my_app\"\n",
	} {
		if cfg, err := Decode(name, []byte(src)); err == nil && cfg.ProjectApp() != "" {
			t.Errorf("%s: ProjectApp = %q, want none", name, cfg.ProjectApp())
		}
	}
	bench := "[frappe]\nversion = \"16\"\n\n[[sites]]\nname = \"a.localhost\"\napps = [\"my_app\"]\n"
	if cfg, err := Decode("weg.toml", []byte(bench)); err != nil || Validate(cfg) == nil {
		t.Errorf("weg.toml with a site naming an unlisted app: %v, want it refused", err)
	}
}
