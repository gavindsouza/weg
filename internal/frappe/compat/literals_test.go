package compat

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// versionLiteral matches Frappe, Python, Node, MariaDB and Redis versions
// written into a string. Only this package may spell them.
var versionLiteral = regexp.MustCompile(`(?i)\b(` +
	`version-\d{2}|v1[3-9](\.\d+)*|frappe[ -]?1[3-9]|python ?3\.\d{1,2}|` +
	`node(js)? ?\d{2}|mariadb ?\d+\.\d+|redis ?\d+(\.\d+)?` +
	`)\b`)

// versionLiterals returns the string literals in Go source src that contain
// a version.
func versionLiterals(src string) []string {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, 0)
	if err != nil {
		return nil
	}
	var found []string
	for _, h := range scanFile(fset, f) {
		found = append(found, h.lit)
	}
	return found
}

type hit struct {
	line int
	lit  string
}

// scanFile returns every string literal in f that contains a version.
func scanFile(fset *token.FileSet, f *ast.File) []hit {
	var found []hit
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		if s, err := strconv.Unquote(lit.Value); err == nil && versionLiteral.MatchString(s) {
			found = append(found, hit{fset.Position(lit.Pos()).Line, s})
		}
		return true
	})
	return found
}

func TestVersionLiteralsDetector(t *testing.T) {
	tests := []struct {
		lit  string
		want bool
	}{
		{"version-15", true},
		{"v16.1.0", true},
		{"python3.11", true},
		{"node 20", true},
		{"Frappe 15", true},
		{"mariadb 10.6", true},
		{"redis 7", true},
		{"v2", false},
		{"version", false},
		{"3", false},
		{"http2", false},
	}
	for _, tt := range tests {
		got := len(versionLiterals("package p\nvar x = "+strconv.Quote(tt.lit)+"\n")) > 0
		if got != tt.want {
			t.Errorf("literal %q detected = %v, want %v", tt.lit, got, tt.want)
		}
	}
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

// legacyPaths returns field 1 of every entry in legacy.txt.
func legacyPaths(t *testing.T, root string) []string {
	t.Helper()
	f, err := os.Open(filepath.Join(root, "legacy.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var paths []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		paths = append(paths, strings.Fields(line)[0])
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return paths
}

func isLegacy(rel string, legacy []string) bool {
	for _, p := range legacy {
		if rel == p || (strings.HasSuffix(p, "/") && strings.HasPrefix(rel, p)) {
			return true
		}
	}
	return false
}

// skipDir reports whether the walk should not enter the directory rel.
func skipDir(rel, name string, legacy []string) bool {
	if rel != "." && (strings.HasPrefix(name, ".") || name == "testdata" || name == "node_modules") {
		return true
	}
	return rel == "internal/frappe/compat" || isLegacy(rel+"/", legacy)
}

// checkedFile reports whether the gate applies to the file rel.
func checkedFile(rel string, legacy []string) bool {
	return strings.HasSuffix(rel, ".go") && !strings.HasSuffix(rel, "_test.go") && !isLegacy(rel, legacy)
}

func TestNoVersionLiteralsOutsideCompat(t *testing.T) {
	root := moduleRoot(t)
	legacy := legacyPaths(t, root)
	var bad []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if skipDir(rel, d.Name(), legacy) {
				return filepath.SkipDir
			}
			return nil
		}
		if !checkedFile(rel, legacy) {
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		for _, h := range scanFile(fset, f) {
			bad = append(bad, rel+":"+strconv.Itoa(h.line)+": "+strconv.Quote(h.lit))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) > 0 {
		t.Errorf("version literals belong in internal/frappe/compat/versions.toml:\n  %s", strings.Join(bad, "\n  "))
	}
}
