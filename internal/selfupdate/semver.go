package selfupdate

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
)

// semver is a parsed MAJOR.MINOR.PATCH[-PRERELEASE][+BUILD] version. Build
// metadata takes no part in ordering, so it is not kept.
type semver struct {
	core [3]uint64
	pre  []string
}

// parseSemver parses v, accepting a leading v.
func parseSemver(v string) (semver, error) {
	s := strings.TrimPrefix(v, "v")
	s, _, _ = strings.Cut(s, "+")
	s, pre, hasPre := strings.Cut(s, "-")
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return semver{}, fmt.Errorf("%q is not a MAJOR.MINOR.PATCH version", v)
	}
	var out semver
	for i, p := range parts {
		n, err := parseNumber(p)
		if err != nil {
			return semver{}, fmt.Errorf("%q is not a MAJOR.MINOR.PATCH version: %w", v, err)
		}
		out.core[i] = n
	}
	if hasPre {
		out.pre = strings.Split(pre, ".")
		for _, id := range out.pre {
			if id == "" {
				return semver{}, fmt.Errorf("%q has an empty prerelease identifier", v)
			}
		}
	}
	return out, nil
}

// parseNumber parses a numeric identifier: digits only, no leading zero.
func parseNumber(s string) (uint64, error) {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return 0, fmt.Errorf("bad number %q", s)
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("bad number %q: %w", s, err)
	}
	return n, nil
}

// compare returns -1, 0 or 1 as a orders before, with or after b, by the
// precedence rules of Semantic Versioning 2.0.0.
func (a semver) compare(b semver) int {
	for i := range a.core {
		if c := cmp.Compare(a.core[i], b.core[i]); c != 0 {
			return c
		}
	}
	switch {
	case len(a.pre) == 0 && len(b.pre) == 0:
		return 0
	case len(a.pre) == 0:
		return 1
	case len(b.pre) == 0:
		return -1
	}
	for i := 0; i < len(a.pre) && i < len(b.pre); i++ {
		if c := compareIdent(a.pre[i], b.pre[i]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a.pre), len(b.pre))
}

// compareIdent orders two prerelease identifiers: numbers numerically and
// before any alphanumeric identifier, which order as ASCII strings.
func compareIdent(a, b string) int {
	an, aErr := strconv.ParseUint(a, 10, 64)
	bn, bErr := strconv.ParseUint(b, 10, 64)
	switch {
	case aErr == nil && bErr == nil:
		return cmp.Compare(an, bn)
	case aErr == nil:
		return -1
	case bErr == nil:
		return 1
	}
	return strings.Compare(a, b)
}

// isNewer reports whether latest orders after current.
func isNewer(latest, current string) (bool, error) {
	l, err := parseSemver(latest)
	if err != nil {
		return false, errs.Failure(errs.CodeFailure, "read the latest release's version", err)
	}
	c, err := parseSemver(current)
	if err != nil {
		return false, errs.Failure(errs.CodeFailure, "read this weg's version", err)
	}
	return l.compare(c) > 0, nil
}
