// Package project finds the weg project a directory belongs to and tells
// which layout it has.
//
// Find walks up from a directory, as git does, and stops at the nearest
// directory that holds a marker of a wanted layout:
//
//	weg.toml                         bench layout
//	pyproject.toml with [tool.weg]   app layout, bench in .weg/bench/
//	.weg/site.toml                   remote export
//
// Local commands want Bench and App; only remote commands want Export.
package project

import (
	"bytes"
	"encoding"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/gavindsouza/weg/internal/errs"
)

// Layout is the shape of a project.
type Layout int

// The layouts Find tells apart.
const (
	// Bench is a directory with weg.toml; the bench is the directory itself.
	Bench Layout = iota
	// App is a Frappe app whose pyproject.toml has [tool.weg]; its bench
	// lives in .weg/bench/.
	App
	// Export is a remote export, a directory with .weg/site.toml.
	Export
)

var _ encoding.TextMarshaler = Layout(0)

// String returns "bench", "app" or "export".
func (l Layout) String() string {
	switch l {
	case Bench:
		return "bench"
	case App:
		return "app"
	case Export:
		return "export"
	default:
		return "unknown"
	}
}

// MarshalText encodes a layout by its name.
func (l Layout) MarshalText() ([]byte, error) {
	return []byte(l.String()), nil
}

// config is the marker file of a layout, relative to the project root.
func (l Layout) config() string {
	switch l {
	case Bench:
		return "weg.toml"
	case App:
		return "pyproject.toml"
	case Export:
		return filepath.Join(".weg", "site.toml")
	default:
		return ""
	}
}

// describe names a layout's marker for messages.
func (l Layout) describe() string {
	switch l {
	case Bench:
		return "weg.toml"
	case App:
		return "[tool.weg] in pyproject.toml"
	case Export:
		return ".weg/site.toml"
	default:
		return ""
	}
}

// Project is a project root and its layout.
type Project struct {
	// Root is the physical directory that holds the marker.
	Root   string `json:"root"`
	Layout Layout `json:"layout"`
	// Config is the path of the marker file: Root's weg.toml,
	// pyproject.toml or .weg/site.toml.
	Config string `json:"config"`
	// BenchDir is Root for a bench and Root/.weg/bench for an app; an
	// export has none.
	BenchDir string `json:"bench_dir,omitempty"`
}

// Find returns the nearest project at or above start whose layout is one
// of want; with no want it looks for Bench and App.
//
// start is made absolute and its symlinks resolved first, so the walk
// follows physical parents. A start that names a file begins at its
// directory. Two wanted markers in one directory are an error, as is a
// pyproject.toml that cannot be read or parsed.
func Find(start string, want ...Layout) (Project, error) {
	if len(want) == 0 {
		want = []Layout{Bench, App}
	}
	dir, err := physical(start)
	if err != nil {
		return Project{}, err
	}
	if info, err := os.Stat(dir); err != nil {
		return Project{}, errs.Usage(errs.CodeUsage, "cannot use "+start+": "+err.Error())
	} else if !info.IsDir() {
		dir = filepath.Dir(dir)
	}
	for {
		found, err := markers(dir, want)
		if err != nil {
			return Project{}, err
		}
		switch len(found) {
		case 0:
		case 1:
			return newProject(dir, found[0]), nil
		default:
			return Project{}, ambiguous(dir, found)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return Project{}, notFound(start, want)
		}
		dir = parent
	}
}

// RelFrom returns p.Root relative to the physical form of dir: "." when
// dir is the root, "../.." two levels below it.
func (p Project) RelFrom(dir string) (string, error) {
	from, err := physical(dir)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(from, p.Root)
	if err != nil {
		return "", errs.Usage(errs.CodeUsage, "cannot relate "+p.Root+" to "+dir+": "+err.Error())
	}
	return rel, nil
}

// physical returns the absolute path of dir with every symlink resolved.
func physical(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", errs.Usage(errs.CodeUsage, "cannot use "+dir+": "+err.Error())
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", errs.Usage(errs.CodeUsage, "cannot use "+dir+": "+err.Error())
	}
	return resolved, nil
}

// markers returns the wanted layouts whose marker is in dir, in want order.
func markers(dir string, want []Layout) ([]Layout, error) {
	var found []Layout
	for _, l := range want {
		ok, err := hasMarker(dir, l)
		if err != nil {
			return nil, err
		}
		if ok {
			found = append(found, l)
		}
	}
	return found, nil
}

// hasMarker reports whether dir holds l's marker. Stat follows a
// symlinked marker file.
func hasMarker(dir string, l Layout) (bool, error) {
	file := filepath.Join(dir, l.config())
	info, err := os.Stat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, errs.Failure(errs.CodeConfig, "cannot check "+file, err)
	}
	if info.IsDir() {
		return false, nil
	}
	if l != App {
		return true, nil
	}
	return hasToolWeg(file)
}

// hasToolWeg reports whether the pyproject.toml at file defines [tool.weg].
func hasToolWeg(file string) (bool, error) {
	data, err := os.ReadFile(filepath.Clean(file))
	if err != nil {
		return false, errs.Failure(errs.CodeConfig, "cannot read "+file, err)
	}
	var doc map[string]any
	meta, err := toml.NewDecoder(bytes.NewReader(data)).Decode(&doc)
	if err != nil {
		return false, errs.Failure(errs.CodeConfig, "cannot parse "+file, err)
	}
	return meta.IsDefined("tool", "weg"), nil
}

func newProject(root string, l Layout) Project {
	p := Project{Root: root, Layout: l, Config: filepath.Join(root, l.config())}
	switch l {
	case Bench:
		p.BenchDir = root
	case App:
		p.BenchDir = filepath.Join(root, ".weg", "bench")
	case Export:
	}
	return p
}

func ambiguous(dir string, found []Layout) error {
	names := make([]string, len(found))
	for i, l := range found {
		names[i] = l.describe()
	}
	list := strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	if len(names) == 2 {
		list = "both " + list
	}
	return errs.Usage(errs.CodeAmbiguousProject, dir+" has "+list+"; keep one")
}

func notFound(start string, want []Layout) error {
	if len(want) == 1 && want[0] == Export {
		return errs.Usage(errs.CodeNoProject,
			"no remote export (.weg/site.toml) at or above "+start+"; clone one with weg remote clone")
	}
	return errs.Usage(errs.CodeNoProject, "no weg project at or above "+start+"; run weg init")
}
