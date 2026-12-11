package env

import (
	"fmt"
	"strconv"
	"strings"
)

// The subset of version specifiers the version change preflight reads:
// PEP 440 in requires-python, npm ranges in engines.node and bench's
// semver specs in [tool.bench.frappe-dependencies]. A specifier is one or
// more alternatives joined by "||"; an alternative is comparators joined
// by commas or spaces, all of which must hold. The operators are >=, >,
// <=, <, ==, =, !=, ~= (PEP 440 compatible release), ^ and ~ (npm), and a
// bare version, which matches every version it is a prefix of ("24" is
// 24.x). A trailing .* or .x is a wildcard. Missing parts compare as 0, so
// a profile's "3.14" is 3.14.0.

// specVersion is a version: numeric parts and an optional pre-release.
type specVersion struct {
	parts []int
	// pre is the pre-release after "-", such as "dev" or "beta.1". A
	// version with one sorts before the same version without.
	pre string
}

type comparator struct {
	op string
	v  specVersion
	// wild marks a trailing .* or .x.
	wild bool
}

// specifier is a parsed specifier: alternatives of comparators.
type specifier [][]comparator

// operators, longest first so "~=" is not read as "~".
var operators = []string{"~=", "==", "!=", ">=", "<=", "^", "~", ">", "<", "="}

// parseSpecifier reads s. An empty s, or one outside the subset, fails.
func parseSpecifier(s string) (specifier, error) {
	var out specifier
	for _, alt := range strings.Split(s, "||") {
		cs, err := parseAlternative(alt)
		if err != nil {
			return nil, fmt.Errorf("version specifier %q: %w", s, err)
		}
		out = append(out, cs)
	}
	return out, nil
}

func parseAlternative(alt string) ([]comparator, error) {
	tokens := strings.Fields(strings.ReplaceAll(alt, ",", " "))
	var out []comparator
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		// ">= 18": an operator written apart from its version.
		if isOperator(tok) && i+1 < len(tokens) {
			i++
			tok += tokens[i]
		}
		c, err := parseComparator(tok)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no version in %q", strings.TrimSpace(alt))
	}
	return out, nil
}

func isOperator(tok string) bool {
	for _, op := range operators {
		if tok == op {
			return true
		}
	}
	return false
}

func parseComparator(tok string) (comparator, error) {
	c := comparator{}
	for _, op := range operators {
		if rest, ok := strings.CutPrefix(tok, op); ok {
			c.op, tok = op, rest
			break
		}
	}
	fields := strings.Split(strings.TrimPrefix(tok, "v"), ".")
	if n := len(fields); n > 1 && (fields[n-1] == "*" || fields[n-1] == "x" || fields[n-1] == "X") {
		c.wild = true
		tok = strings.Join(fields[:n-1], ".")
	}
	v, ok := parseVersion(tok)
	if !ok {
		return comparator{}, fmt.Errorf("%q is not a version", tok)
	}
	if c.op == "~=" && len(v.parts) < 2 {
		return comparator{}, fmt.Errorf("~=%s needs at least two parts", tok)
	}
	c.v = v
	return c, nil
}

// parseVersion reads "3.14", "v24", "15.129.0" or "17.0.0-dev": one to four
// numeric parts, then an optional "-" pre-release and "+" build, which is
// ignored.
func parseVersion(s string) (specVersion, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	s, _, _ = strings.Cut(s, "+")
	s, pre, _ := strings.Cut(s, "-")
	fields := strings.Split(s, ".")
	if s == "" || len(fields) > 4 {
		return specVersion{}, false
	}
	v := specVersion{pre: pre}
	for _, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil || n < 0 || f != strconv.Itoa(n) {
			return specVersion{}, false
		}
		v.parts = append(v.parts, n)
	}
	return v, true
}

func (v specVersion) part(i int) int {
	if i < len(v.parts) {
		return v.parts[i]
	}
	return 0
}

// compare orders v and w: missing parts are 0, and a pre-release sorts
// before its release.
func (v specVersion) compare(w specVersion) int {
	for i := range max(len(v.parts), len(w.parts)) {
		if d := v.part(i) - w.part(i); d != 0 {
			return d
		}
	}
	switch {
	case v.pre == w.pre:
		return 0
	case v.pre == "":
		return 1
	case w.pre == "":
		return -1
	}
	return strings.Compare(v.pre, w.pre)
}

// hasPrefix reports whether v's first parts are prefix.
func (v specVersion) hasPrefix(prefix []int) bool {
	for i, p := range prefix {
		if v.part(i) != p {
			return false
		}
	}
	return true
}

// admits reports whether v satisfies the specifier.
func (s specifier) admits(v specVersion) bool {
	for _, alt := range s {
		all := true
		for _, c := range alt {
			if !c.admits(v) {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}

func (c comparator) admits(v specVersion) bool {
	d := v.compare(c.v)
	switch c.op {
	case ">=":
		return d >= 0
	case ">":
		return d > 0
	case "<=":
		return d <= 0
	case "<":
		return d < 0
	case "==", "=", "":
		return c.matches(v)
	case "!=":
		return !c.matches(v)
	case "~=":
		return d >= 0 && v.hasPrefix(c.v.parts[:len(c.v.parts)-1])
	case "^":
		return d >= 0 && v.compare(caretLimit(c.v)) < 0
	case "~":
		return d >= 0 && v.hasPrefix(c.v.parts[:min(2, len(c.v.parts))])
	}
	return false
}

// matches is equality: a prefix match for a wildcard, for a bare or "="
// version of fewer than three parts, and otherwise the same version.
func (c comparator) matches(v specVersion) bool {
	if c.wild || (c.op != "==" && len(c.v.parts) < 3) {
		return v.hasPrefix(c.v.parts)
	}
	return v.compare(c.v) == 0
}

// caretLimit is the first version ^v excludes: the first non-zero part
// raised by one, as npm reads it (^20 is <21, ^0.2.3 is <0.3).
func caretLimit(v specVersion) specVersion {
	i := len(v.parts) - 1
	for j, p := range v.parts {
		if p != 0 {
			i = j
			break
		}
	}
	limit := append([]int(nil), v.parts[:i+1]...)
	limit[i]++
	return specVersion{parts: limit}
}
