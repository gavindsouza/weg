// Package scaffold renders the files of a new project from embedded
// templates: an app's pyproject.toml, module and CI workflow, a bench's
// weg.toml and the weg.toml of a throwaway test bench. Every version comes
// from compat; no Go code spells one.
package scaffold

import (
	"embed"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe/compat"
)

//go:embed all:templates
var templateFS embed.FS

// DefaultRequiresPython is the Python range a new app declares.
const DefaultRequiresPython = ">=3.10"

// File is one generated file; Path is relative to the project root.
type File struct {
	Path string
	Data []byte
}

// MatrixRow is one Frappe major in the CI matrix.
type MatrixRow struct {
	Version string
	Branch  string
	Python  string
	Node    string
}

// AppData describes an app-centric project.
type AppData struct {
	Name           string // the project name, as in pyproject.toml
	Module         string // the Python module, from Module
	Title          string
	Description    string
	Author         string
	Email          string
	License        string // default MIT
	Frappe         int    // the Frappe major the dev site runs
	Majors         []int  // every major the app supports; default Frappe alone
	Database       string // default mariadb
	Site           string // default <module>.localhost, with "-" for "_"
	RequiresPython string // default DefaultRequiresPython
}

// BenchApp is one app of a bench: a git url with a branch, or a local path.
type BenchApp struct {
	Name   string
	URL    string
	Branch string
	Path   string
}

// BenchSite is one site of a bench.
type BenchSite struct {
	Name    string
	Default bool
	Apps    []string
}

// BenchData describes a bench-centric project. frappe itself is always the
// first app and is not listed in Apps.
type BenchData struct {
	Frappe   int
	Database string // default mariadb
	Apps     []BenchApp
	Sites    []BenchSite
}

// TestBenchData describes a throwaway bench that runs one app's tests: the
// app under test is linked from AppPath, the others are cloned.
type TestBenchData struct {
	Frappe    int
	Database  string // default mariadb
	FrappeURL string // default DefaultFrappeURL
	AppName   string
	AppPath   string // absolute
	Others    []BenchApp
}

const defaultDatabase = "mariadb"

// DefaultFrappeURL is where a bench clones frappe from unless told otherwise.
const DefaultFrappeURL = "https://github.com/frappe/frappe"

var moduleStrip = regexp.MustCompile(`[^a-zA-Z0-9_]`)

// Module converts an app name such as my-app to its Python module, my_app. It
// refuses a name that leaves nothing, starts with a digit or is frappe.
func Module(name string) (string, error) {
	mod := strings.ToLower(moduleStrip.ReplaceAllString(strings.ReplaceAll(name, "-", "_"), ""))
	switch {
	case mod == "":
		return "", errs.Usage(errs.CodeUsage,
			"the app name "+strconv.Quote(name)+" has no letters or digits to build a module name from")
	case mod[0] >= '0' && mod[0] <= '9':
		return "", errs.Usage(errs.CodeUsage,
			"the app name "+strconv.Quote(name)+" gives the module "+mod+", which starts with a digit; Python modules cannot")
	case mod == "frappe":
		return "", errs.Usage(errs.CodeUsage, "an app cannot be called frappe; it is the framework's own name")
	}
	return mod, nil
}

// Title converts an app name such as my-app to My App.
func Title(name string) string {
	words := strings.Fields(strings.NewReplacer("-", " ", "_", " ").Replace(name))
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + strings.ToLower(w[1:])
	}
	return strings.Join(words, " ")
}

// Matrix returns the CI matrix rows for the given Frappe majors, ascending
// and without duplicates, with branch, Python and Node from compat.
func Matrix(majors []int) ([]MatrixRow, error) {
	if len(majors) == 0 {
		return nil, errs.Usage(errs.CodeUsage, "no Frappe version to build a matrix from")
	}
	sorted := slices.Clone(majors)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	rows := make([]MatrixRow, 0, len(sorted))
	for _, m := range sorted {
		p, err := compat.Lookup(m)
		if err != nil {
			return nil, err
		}
		rows = append(rows, MatrixRow{Version: strconv.Itoa(m), Branch: p.Branch, Python: p.Python, Node: p.Node})
	}
	return rows, nil
}

// frappeRange is the [tool.bench.frappe-dependencies] range covering majors.
func frappeRange(majors []int) string {
	return ">=" + strconv.Itoa(slices.Min(majors)) + ".0.0,<" + strconv.Itoa(slices.Max(majors)+1) + ".0.0"
}
