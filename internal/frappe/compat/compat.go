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
	Major  int    `toml:"-"`
	Branch string `toml:"branch"`
	Python string `toml:"python"`
	Node   string `toml:"node"`
	// NodeDevbox is the devbox version spec for Node: the major, or a
	// release pinned where the newest of that major is not in the binary
	// cache.
	NodeDevbox     string `toml:"node_devbox"`
	PackageManager string `toml:"package_manager"`
	// PackageManagerVersion is the major of the package manager.
	PackageManagerVersion string `toml:"package_manager_version"`
	MariaDB               string `toml:"mariadb"`
	Redis                 string `toml:"redis"`
	Wkhtmltopdf           string `toml:"wkhtmltopdf"`
	// Develop marks the best-effort develop profile (ADR 0008).
	Develop bool `toml:"-"`
}

// devboxNames maps each tool to its devbox package name.
var devboxNames = mustDecodeDevbox(versionsData)

var profiles = mustDecode(versionsData)

var tools = mustDecodeTools(versionsData)

func mustDecodeTools(data string) map[string]string {
	var raw struct {
		Tools map[string]string `toml:"tools"`
	}
	if _, err := toml.Decode(data, &raw); err != nil {
		panic("compat: embedded versions.toml is invalid: " + err.Error())
	}
	return raw.Tools
}

// BuildPackage is a devbox package the Python dependencies of a Frappe
// major need to build, with the outputs to install when the default ones
// are not enough.
type BuildPackage struct {
	Name    string   `toml:"name"`
	Version string   `toml:"version"`
	Outputs []string `toml:"outputs"`
}

var pythonBuild = mustDecodeBuild(versionsData)

func mustDecodeBuild(data string) map[string][]BuildPackage {
	var raw struct {
		Build map[string][]BuildPackage `toml:"python_build"`
	}
	if _, err := toml.Decode(data, &raw); err != nil {
		panic("compat: embedded versions.toml is invalid: " + err.Error())
	}
	return raw.Build
}

// PythonBuildPackages returns the devbox packages p's Python dependencies
// need to build, in versions.toml order; none for most majors.
func PythonBuildPackages(p Profile) []BuildPackage {
	return pythonBuild[strconv.Itoa(p.Major)]
}

var mariadbSupported = mustDecodeMariaDB(versionsData)

func mustDecodeMariaDB(data string) map[string]string {
	var raw struct {
		MariaDB map[string]string `toml:"mariadb_supported"`
	}
	if _, err := toml.Decode(data, &raw); err != nil {
		panic("compat: embedded versions.toml is invalid: " + err.Error())
	}
	return raw.MariaDB
}

// MariaDBSupported returns the range of MariaDB versions Frappe major
// accepts without a warning, as a specifier such as ">=10.6,<11.9". Empty
// means versions.toml records none for that major.
func MariaDBSupported(major int) string {
	return mariadbSupported[strconv.Itoa(major)]
}

// ProcessComposePin returns the process-compose version every bench pins.
func ProcessComposePin() string {
	return tools["process_compose"]
}

// decode parses the versions table into profiles keyed by major.
func decode(data string) (map[int]Profile, error) {
	var raw struct {
		Frappe   map[string]Profile        `toml:"frappe"`
		Devbox   map[string]string         `toml:"devbox"`
		Features map[string]string         `toml:"features"`
		Tools    map[string]string         `toml:"tools"`
		MariaDB  map[string]string         `toml:"mariadb_supported"`
		Build    map[string][]BuildPackage `toml:"python_build"`
	}
	md, err := toml.Decode(data, &raw)
	if err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	if un := md.Undecoded(); len(un) > 0 {
		return nil, fmt.Errorf("unknown key %s", un[0])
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

// decodeDevbox returns the [devbox] table.
func decodeDevbox(data string) (map[string]string, error) {
	var raw struct {
		Devbox map[string]string `toml:"devbox"`
	}
	if _, err := toml.Decode(data, &raw); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	return raw.Devbox, nil
}

func mustDecodeDevbox(data string) map[string]string {
	d, err := decodeDevbox(data)
	if err != nil {
		panic("compat: embedded versions.toml is invalid: " + err.Error())
	}
	return d
}

func mustDecode(data string) map[int]Profile {
	p, err := decode(data)
	if err != nil {
		panic("compat: embedded versions.toml is invalid: " + err.Error())
	}
	return p
}

var features = mustDecodeFeatures(versionsData)

// decodeFeatures returns the [features] table.
func decodeFeatures(data string) (map[string]string, error) {
	var raw struct {
		Features map[string]string `toml:"features"`
	}
	if _, err := toml.Decode(data, &raw); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	return raw.Features, nil
}

func mustDecodeFeatures(data string) map[string]string {
	f, err := decodeFeatures(data)
	if err != nil {
		panic("compat: embedded versions.toml is invalid: " + err.Error())
	}
	return f
}

// FeatureMinimum returns the first Frappe version with the optional feature
// name, such as "flow", as versions.toml records it.
func FeatureMinimum(name string) (string, error) {
	if v, ok := features[name]; ok {
		return v, nil
	}
	return "", errs.Failure(errs.CodeFailure, fmt.Sprintf("versions.toml records no Frappe feature %q", name), nil)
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

var versionBranchPattern = regexp.MustCompile(`^version-\d+$`)

// IsVersionBranch reports whether branch is one of Frappe's version
// branches, such as the one each profile names, which Frappe and its apps
// keep one of per major.
func IsVersionBranch(branch string) bool {
	return versionBranchPattern.MatchString(branch)
}

// Resolve returns the profile for a configured Frappe version or branch. It
// accepts every form ParseMajor does. "develop" yields the newest supported
// profile on the develop branch, marked best-effort.
func Resolve(s string) (Profile, error) {
	if strings.TrimSpace(s) == "develop" {
		majors := Supported()
		p := profiles[majors[len(majors)-1]]
		p.Branch = "develop"
		p.Develop = true
		return p, nil
	}
	major, err := ParseMajor(s)
	if err != nil {
		return Profile{}, errs.Usage(errs.CodeUnsupportedVersion,
			fmt.Sprintf("%q is not a supported Frappe version; use 15, 16 or develop", s))
	}
	return Lookup(major)
}
