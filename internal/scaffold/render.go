package scaffold

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"sync"
	"text/template"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
	"github.com/gavindsouza/weg/internal/frappe/compat"
)

// parse reads every embedded template once. Templates use [[ ]] as
// delimiters, because the CI workflow holds GitHub's ${{ }} expressions, and
// a key missing from the data is an error. Each is named by its path under
// templates/; toolweg.toml.tmpl also defines "toolweg", which the app's
// pyproject.toml includes.
var parse = sync.OnceValues(func() (*template.Template, error) {
	root := template.New("").Delims("[[", "]]").Option("missingkey=error").Funcs(template.FuncMap{
		"toml": wegtoml.Quote,
		"py":   jsonString,
	})
	err := fs.WalkDir(templateFS, "templates", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		src, err := fs.ReadFile(templateFS, p)
		if err != nil {
			return fmt.Errorf("read %s: %w", p, err)
		}
		if _, err = root.New(strings.TrimPrefix(p, "templates/")).Parse(string(src)); err != nil {
			return fmt.Errorf("parse %s: %w", p, err)
		}
		return nil
	})
	if err != nil {
		return nil, errs.Failure(errs.CodeFailure, "the embedded project templates are invalid", err)
	}
	return root, nil
})

// jsonString quotes s as a double-quoted string that Python and YAML read the
// same way.
func jsonString(s string) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return "", fmt.Errorf("quote a string: %w", err)
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

func render(name string, data any) ([]byte, error) {
	root, err := parse()
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := root.ExecuteTemplate(&buf, name, data); err != nil {
		return nil, errs.Failure(errs.CodeFailure, "render "+name, err)
	}
	return buf.Bytes(), nil
}

// appFile maps a template to the path it writes; "module" in either is the
// app's module.
type appFile struct {
	tmpl string
	path string
	ci   bool
}

var appFiles = []appFile{
	{tmpl: "app/pyproject.toml.tmpl", path: "pyproject.toml"},
	{tmpl: "app/README.md.tmpl", path: "README.md"},
	{tmpl: "app/gitignore.tmpl", path: ".gitignore"},
	{tmpl: "app/module/__init__.py.tmpl", path: "module/__init__.py"},
	{tmpl: "app/module/hooks.py.tmpl", path: "module/hooks.py"},
	{tmpl: "app/module/modules.txt.tmpl", path: "module/modules.txt"},
	{tmpl: "app/module/patches.txt.tmpl", path: "module/patches.txt"},
	{tmpl: "app/module/module/__init__.py.tmpl", path: "module/module/__init__.py"},
	{tmpl: "app/module/tests/__init__.py.tmpl", path: "module/tests/__init__.py"},
	{tmpl: "app/module/tests/test_module.py.tmpl", path: "module/tests/test_module.py"},
	{tmpl: "app/ci.yml.tmpl", path: ".github/workflows/ci.yml", ci: true},
}

// modulePath replaces the path elements named "module" with the module.
func modulePath(p, module string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		switch part {
		case "module":
			parts[i] = module
		case "test_module.py":
			parts[i] = "test_" + module + ".py"
		}
	}
	return path.Join(parts...)
}

// appView is AppData with the values derived from compat.
type appView struct {
	AppData
	FrappeVersion string
	FrappeRange   string
	Matrix        []MatrixRow
}

func newAppView(d AppData) (appView, error) {
	if d.Name == "" {
		return appView{}, errs.Usage(errs.CodeUsage, "the app needs a name")
	}
	mod, err := Module(d.Module)
	if err != nil || mod != d.Module {
		return appView{}, errs.Usage(errs.CodeUsage,
			"the module "+strconv.Quote(d.Module)+" is not a Python module name; use Module to make one")
	}
	if len(d.Majors) == 0 {
		d.Majors = []int{d.Frappe}
	}
	if !containsInt(d.Majors, d.Frappe) {
		return appView{}, errs.Usage(errs.CodeUsage,
			"the dev site runs Frappe "+strconv.Itoa(d.Frappe)+", which is not among the supported versions")
	}
	matrix, err := Matrix(d.Majors)
	if err != nil {
		return appView{}, err
	}
	d.License = orDefault(d.License, "MIT")
	d.Database = orDefault(d.Database, defaultDatabase)
	d.RequiresPython = orDefault(d.RequiresPython, DefaultRequiresPython)
	d.Site = orDefault(d.Site, strings.ReplaceAll(d.Module, "_", "-")+".localhost")
	d.Title = orDefault(d.Title, Title(d.Name))
	return appView{
		AppData: d, FrappeVersion: strconv.Itoa(d.Frappe), FrappeRange: frappeRange(d.Majors), Matrix: matrix,
	}, nil
}

// App renders an app-centric project: pyproject.toml with its [tool.weg]
// block, the app's module with a passing test, a README and .gitignore, and
// the CI workflow when withCI.
func App(d AppData, withCI bool) ([]File, error) {
	v, err := newAppView(d)
	if err != nil {
		return nil, err
	}
	var files []File
	for _, f := range appFiles {
		if f.ci && !withCI {
			continue
		}
		data, err := render(f.tmpl, v)
		if err != nil {
			return nil, err
		}
		files = append(files, File{Path: modulePath(f.path, v.Module), Data: data})
	}
	return files, nil
}

// ToolWeg renders the [tool.weg] block alone, for init to add to an app's
// existing pyproject.toml with wegtoml.ReplaceToolWeg.
func ToolWeg(d AppData) ([]byte, error) {
	v, err := newAppView(d)
	if err != nil {
		return nil, err
	}
	return render("toolweg", v)
}

// AppIgnore renders the .gitignore new writes for an app, for init to
// take the lines an app's existing .gitignore lacks.
func AppIgnore() ([]byte, error) {
	return render("app/gitignore.tmpl", nil)
}

// benchView is what the bench templates read.
type benchView struct {
	BenchData
	FrappeVersion string
	Branch        string
}

func newBenchView(frappe int, database string, apps []BenchApp) (benchView, error) {
	p, err := compat.Lookup(frappe)
	if err != nil {
		return benchView{}, err
	}
	for _, a := range apps {
		switch {
		case a.Name == "" || a.Name == "frappe":
			return benchView{}, errs.Usage(errs.CodeUsage, "an app needs a name other than frappe, which every bench has")
		case (a.URL == "") == (a.Path == ""):
			return benchView{}, errs.Usage(errs.CodeUsage, "app "+a.Name+" needs a url or a path, not both and not neither")
		}
	}
	return benchView{
		BenchData:     BenchData{Frappe: frappe, Database: orDefault(database, defaultDatabase), Apps: apps},
		FrappeVersion: strconv.Itoa(frappe),
		Branch:        p.Branch,
	}, nil
}

// Bench renders a bench-centric project: weg.toml and .gitignore.
func Bench(d BenchData) ([]File, error) {
	v, err := newBenchView(d.Frappe, d.Database, d.Apps)
	if err != nil {
		return nil, err
	}
	v.Sites = d.Sites
	toml, err := render("bench/weg.toml.tmpl", v)
	if err != nil {
		return nil, err
	}
	ignore, err := render("bench/gitignore.tmpl", v)
	if err != nil {
		return nil, err
	}
	return []File{{Path: "weg.toml", Data: toml}, {Path: ".gitignore", Data: ignore}}, nil
}

type testBenchView struct {
	benchView
	FrappeURL string
	AppName   string
	AppPath   string
	Others    []BenchApp
	SiteApps  []string
}

// TestBench renders the weg.toml of a throwaway bench that runs one app's
// tests on the site test.localhost, with frappe cloned from d.FrappeURL on
// the major's branch.
func TestBench(d TestBenchData) ([]byte, error) {
	if d.AppName == "" || !path.IsAbs(d.AppPath) {
		return nil, errs.Usage(errs.CodeUsage, "the app under test needs a name and an absolute path")
	}
	for _, o := range d.Others {
		if o.URL == "" {
			return nil, errs.Usage(errs.CodeUsage, "app "+o.Name+" needs a url")
		}
	}
	v, err := newBenchView(d.Frappe, d.Database, append([]BenchApp{{Name: d.AppName, Path: d.AppPath}}, d.Others...))
	if err != nil {
		return nil, err
	}
	siteApps := []string{"frappe"}
	for _, o := range d.Others {
		siteApps = append(siteApps, o.Name)
	}
	return render("testbench/weg.toml.tmpl", testBenchView{
		benchView: v, FrappeURL: orDefault(d.FrappeURL, DefaultFrappeURL),
		AppName: d.AppName, AppPath: d.AppPath, Others: d.Others, SiteApps: append(siteApps, d.AppName),
	})
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
