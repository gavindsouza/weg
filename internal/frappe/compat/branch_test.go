package compat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// version is a dotted numeric version; missing parts are zero.
type version [3]int

func parseVersion(s string) (version, bool) {
	var v version
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) > len(v) {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

func (a version) cmp(b version) int {
	for i := range a {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// satisfiesPython reports whether v meets every comma-separated clause of a
// requires-python specifier. v is a major.minor profile value; the compatible
// release and equality operators compare only the parts the clause names.
func satisfiesPython(v, spec string) bool {
	have, ok := parseVersion(v)
	if !ok {
		return false
	}
	for _, clause := range strings.Split(spec, ",") {
		if !pythonClause(have, strings.TrimSpace(clause)) {
			return false
		}
	}
	return true
}

func pythonClause(have version, clause string) bool {
	for _, op := range []string{"~=", ">=", "<=", "==", ">", "<"} {
		if !strings.HasPrefix(clause, op) {
			continue
		}
		want, ok := parseVersion(strings.TrimPrefix(clause, op))
		return ok && compareOp(have, op, want, strings.Count(clause, "."))
	}
	return false
}

func compareOp(have version, op string, want version, dots int) bool {
	c := have.cmp(want)
	switch op {
	case ">=":
		return c >= 0
	case ">":
		return c > 0
	case "<=":
		return c <= 0
	case "<":
		return c < 0
	case "==":
		return c == 0
	}
	// ~=: at least want, and equal on every part but the last named one.
	return c >= 0 && have[0] == want[0] && (dots < 2 || have[1] == want[1])
}

// satisfiesNode reports whether major meets a space-separated range of
// >=, > , <=, < and ^ comparators.
func satisfiesNode(major, rng string) bool {
	have, ok := parseVersion(major)
	if !ok {
		return false
	}
	for _, c := range strings.Fields(rng) {
		if !nodeClause(have, c) {
			return false
		}
	}
	return true
}

func nodeClause(have version, c string) bool {
	if rest, ok := strings.CutPrefix(c, "^"); ok {
		want, ok := parseVersion(rest)
		return ok && have[0] == want[0] && have.cmp(want) >= 0
	}
	for _, op := range []string{">=", "<=", ">", "<"} {
		if rest, ok := strings.CutPrefix(c, op); ok {
			want, ok := parseVersion(rest)
			return ok && compareOp(have, op, want, 0)
		}
	}
	return false
}

func TestSpecCheckers(t *testing.T) {
	py := []struct {
		v, spec string
		want    bool
	}{
		{"3.11", ">=3.11,<3.15", true},
		{"3.15", ">=3.11,<3.15", false},
		{"3.10", ">=3.11", false},
		{"3.14", "==3.14", true},
		{"3.14", ">3.14", false},
		{"3.14", "<=3.14", true},
		{"3.12", "~=3.11", true},
		{"3.12", "~=3.11.0", false},
	}
	for _, tt := range py {
		if got := satisfiesPython(tt.v, tt.spec); got != tt.want {
			t.Errorf("satisfiesPython(%q, %q) = %v", tt.v, tt.spec, got)
		}
	}
	node := []struct {
		v, rng string
		want   bool
	}{
		{"20", ">=18", true},
		{"16", ">=18", false},
		{"20", ">=18 <22", true},
		{"24", ">=18 <22", false},
		{"20", "^20", true},
		{"20", "^18", false},
	}
	for _, tt := range node {
		if got := satisfiesNode(tt.v, tt.rng); got != tt.want {
			t.Errorf("satisfiesNode(%q, %q) = %v", tt.v, tt.rng, got)
		}
	}
}

func TestProfilesMatchBranchMetadata(t *testing.T) {
	for _, major := range Supported() {
		p, err := Lookup(major)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join("testdata", "frappe", p.Branch)
		checkPython(t, p, filepath.Join(dir, "pyproject.toml"))
		checkNode(t, p, filepath.Join(dir, "package.json"))
	}
}

func checkPython(t *testing.T, p Profile, path string) {
	t.Helper()
	var doc struct {
		Project struct {
			RequiresPython string `toml:"requires-python"`
		} `toml:"project"`
	}
	if _, err := toml.DecodeFile(path, &doc); err != nil {
		t.Fatal(err)
	}
	spec := doc.Project.RequiresPython
	if spec == "" {
		t.Fatalf("%s has no project.requires-python", path)
	}
	if !satisfiesPython(p.Python, spec) {
		t.Errorf("%s: python %s does not satisfy %q", p.Branch, p.Python, spec)
	}
}

func checkNode(t *testing.T, p Profile, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Engines struct {
			Node string `json:"node"`
		} `json:"engines"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Engines.Node == "" {
		return
	}
	if !satisfiesNode(p.Node, doc.Engines.Node) {
		t.Errorf("%s: node %s does not satisfy %q", p.Branch, p.Node, doc.Engines.Node)
	}
}
