// Package compat describes the toolchain each supported Frappe major needs.
// The data lives in versions.toml; no other package may spell a version.
package compat

import (
	_ "embed"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/gavindsouza/weg/internal/errs"
)

//go:embed versions.toml
var versionsData string

// Profile is the toolchain for one Frappe major.
type Profile struct {
	Major          int    `toml:"-"`
	Branch         string `toml:"branch"`
	Python         string `toml:"python"`
	Node           string `toml:"node"`
	PackageManager string `toml:"package_manager"`
	MariaDB        string `toml:"mariadb"`
	Redis          string `toml:"redis"`
}

var profiles = mustDecode(versionsData)

// decode parses the versions table into profiles keyed by major.
func decode(data string) (map[int]Profile, error) {
	var raw struct {
		Frappe map[string]Profile `toml:"frappe"`
	}
	if _, err := toml.Decode(data, &raw); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	out := make(map[int]Profile, len(raw.Frappe))
	for key, p := range raw.Frappe {
		major, err := strconv.Atoi(key)
		if err != nil {
			return nil, fmt.Errorf("frappe major %q is not a number", key)
		}
		p.Major = major
		out[major] = p
	}
	return out, nil
}

func mustDecode(data string) map[int]Profile {
	p, err := decode(data)
	if err != nil {
		panic("compat: embedded versions.toml is invalid: " + err.Error())
	}
	return p
}

// Lookup returns the profile for a Frappe major.
func Lookup(major int) (Profile, error) {
	if p, ok := profiles[major]; ok {
		return p, nil
	}
	return Profile{}, errs.Usage(errs.CodeUnsupportedVersion,
		fmt.Sprintf("Frappe v%d is not supported; supported versions are v15 and v16", major))
}

// Supported returns the supported majors in ascending order.
func Supported() []int {
	majors := make([]int, 0, len(profiles))
	for m := range profiles {
		majors = append(majors, m)
	}
	sort.Ints(majors)
	return majors
}

var majorPattern = regexp.MustCompile(`^(?:version-|v)?(\d+)(?:\.\d+)*$`)

// ParseMajor reads a major from "15", "v15", "version-15", "15.3.1" or
// "v16.2.0".
func ParseMajor(s string) (int, error) {
	m := majorPattern.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, errs.Usage(errs.CodeUsage, fmt.Sprintf("%q is not a Frappe version; use a major such as 15 or v16", s))
	}
	major, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, errs.Usage(errs.CodeUsage, fmt.Sprintf("%q is not a Frappe version", s))
	}
	return major, nil
}
