// Package pyproject reads the parts of an app's pyproject.toml that weg
// uses: the Python versions the app supports and the Frappe apps it
// declares it needs, which a Frappe version change checks, and the
// development packages bench adds to a dev bench. Every other key is
// ignored, and the file is never written.
package pyproject

import (
	"github.com/BurntSushi/toml"

	"github.com/gavindsouza/weg/internal/errs"
)

// Info is what Decode reads.
type Info struct {
	// RequiresPython is [project] requires-python, a PEP 440 specifier
	// such as ">=3.11,<3.15". Empty means the file sets none.
	RequiresPython string
	// FrappeDependencies is [tool.bench.frappe-dependencies]: each app
	// name with the version range it needs, such as "frappe" with
	// ">=15.111.0,<16.0.0". Nil means the file has no such table.
	FrappeDependencies map[string]string
	// DevDependencies is [tool.bench.dev-dependencies]: each Python
	// package with its version specifier, such as "coverage" with
	// "~=6.5.0", that `bench setup requirements --dev` installs. Nil
	// means the file has no such table.
	DevDependencies map[string]string
}

type document struct {
	Project struct {
		RequiresPython string `toml:"requires-python"`
	} `toml:"project"`
	Tool struct {
		Bench struct {
			// Decoded loosely: the decoder turns a string into an empty
			// map without an error, so the type is checked below.
			FrappeDependencies any `toml:"frappe-dependencies"`
			DevDependencies    any `toml:"dev-dependencies"`
		} `toml:"bench"`
	} `toml:"tool"`
}

// Decode reads src, the content of a pyproject.toml. A file that is not
// TOML, or whose keys have other types, fails with a config error.
func Decode(src []byte) (Info, error) {
	var doc document
	if _, err := toml.Decode(string(src), &doc); err != nil {
		return Info{}, errs.Failure(errs.CodeConfig, "parse pyproject.toml", err)
	}
	info := Info{RequiresPython: doc.Project.RequiresPython}
	if raw := doc.Tool.Bench.FrappeDependencies; raw != nil {
		deps, err := dependencies("frappe-dependencies", raw)
		if err != nil {
			return Info{}, err
		}
		info.FrappeDependencies = deps
	}
	if raw := doc.Tool.Bench.DevDependencies; raw != nil {
		deps, err := dependencies("dev-dependencies", raw)
		if err != nil {
			return Info{}, err
		}
		info.DevDependencies = deps
	}
	return info, nil
}

// dependencies checks that v, the decoded [tool.bench.<key>], is a table
// of strings.
func dependencies(key string, v any) (map[string]string, error) {
	table, ok := v.(map[string]any)
	if !ok {
		return nil, errs.Failure(errs.CodeConfig, "pyproject.toml: [tool.bench."+key+"] is not a table", nil)
	}
	out := make(map[string]string, len(table))
	for name, spec := range table {
		s, ok := spec.(string)
		if !ok {
			return nil, errs.Failure(errs.CodeConfig,
				"pyproject.toml: [tool.bench."+key+"] "+name+" is not a string", nil)
		}
		out[name] = s
	}
	return out, nil
}
