// Package devbox reads and writes a bench's devbox.json.
//
// Keys weg does not manage are kept as they were read. Output keys are
// sorted, so the file is stable between runs.
package devbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
)

// File is a parsed devbox.json.
type File struct {
	keys map[string]json.RawMessage
	// exists reports whether the file was on disk when loaded.
	exists bool
	mode   os.FileMode
}

// Load reads the file at path. A missing file gives an empty File.
func Load(path string) (*File, error) {
	f := &File{keys: map[string]json.RawMessage{}, mode: 0o644}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, errs.Failure(errs.CodeConfig, "read "+path, err)
	}
	if st, err := os.Stat(path); err == nil {
		f.mode = st.Mode().Perm()
	}
	f.exists = true
	if len(bytes.TrimSpace(data)) == 0 {
		return f, nil
	}
	if err := json.Unmarshal(data, &f.keys); err != nil {
		return nil, errs.Failure(errs.CodeConfig, "parse "+path, err)
	}
	if f.keys == nil {
		f.keys = map[string]json.RawMessage{}
	}
	return f, nil
}

// Exists reports whether the file was on disk when it was loaded.
func (f *File) Exists() bool { return f.exists }

// SetPackages merges name to version pairs into "packages". The legacy list
// form ("name@version" strings) is converted to the map form; a package
// given in the object form is kept as it is unless pkgs names it.
func (f *File) SetPackages(pkgs map[string]string) error {
	cur, err := f.currentPackages()
	if err != nil {
		return err
	}
	for k, v := range pkgs {
		raw, err := json.Marshal(v)
		if err != nil {
			return errs.Failure(errs.CodeFailure, "encode devbox.json", err)
		}
		cur[k] = raw
	}
	return f.set("packages", cur)
}

// SetPackageOutputs sets package name to version in the object form
// devbox uses to install more than the default outputs, such as a
// library's dev output with its headers and pkg-config files.
func (f *File) SetPackageOutputs(name, version string, outputs []string) error {
	cur, err := f.currentPackages()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(struct {
		Version string   `json:"version"`
		Outputs []string `json:"outputs"`
	}{version, outputs})
	if err != nil {
		return errs.Failure(errs.CodeFailure, "encode devbox.json", err)
	}
	cur[name] = raw
	return f.set("packages", cur)
}

// Package returns the version "packages" pins name to, in the string or
// the object form. ok is false when the file does not list name.
func (f *File) Package(name string) (version string, ok bool, err error) {
	cur, err := f.currentPackages()
	if err != nil {
		return "", false, err
	}
	raw, ok := cur[name]
	if !ok {
		return "", false, nil
	}
	if json.Unmarshal(raw, &version) == nil {
		return version, true, nil
	}
	var obj struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return "", false, errs.Failure(errs.CodeConfig,
			`devbox.json package "`+name+`" is neither a version nor an object`, err)
	}
	return obj.Version, true, nil
}

func (f *File) currentPackages() (map[string]json.RawMessage, error) {
	cur := map[string]json.RawMessage{}
	raw, ok := f.keys["packages"]
	if !ok {
		return cur, nil
	}
	err := json.Unmarshal(raw, &cur)
	if err == nil {
		if cur == nil {
			cur = map[string]json.RawMessage{}
		}
		return cur, nil
	}
	var list []string
	if lerr := json.Unmarshal(raw, &list); lerr != nil {
		return nil, errs.Failure(errs.CodeConfig, `devbox.json "packages" is neither a map nor a list`, err)
	}
	cur = map[string]json.RawMessage{}
	for _, p := range list {
		n, v, ok := strings.Cut(p, "@")
		if !ok {
			v = "latest"
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, errs.Failure(errs.CodeFailure, "encode devbox.json", err)
		}
		cur[n] = raw
	}
	return cur, nil
}

// SetEnv merges variables into "env".
func (f *File) SetEnv(env map[string]string) error {
	cur := map[string]string{}
	if raw, ok := f.keys["env"]; ok {
		if err := json.Unmarshal(raw, &cur); err != nil {
			return errs.Failure(errs.CodeConfig, `devbox.json "env" is not a map of strings`, err)
		}
	}
	for k, v := range env {
		cur[k] = v
	}
	return f.set("env", cur)
}

func (f *File) set(key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return errs.Failure(errs.CodeFailure, "encode devbox.json", err)
	}
	f.keys[key] = raw
	return nil
}

// Bytes renders the file with a 2-space indent and a trailing newline.
func (f *File) Bytes() ([]byte, error) {
	data, err := json.MarshalIndent(f.keys, "", "  ")
	if err != nil {
		return nil, errs.Failure(errs.CodeFailure, "encode devbox.json", err)
	}
	return append(data, '\n'), nil
}

// Save writes the file atomically, keeping the mode of the file it was
// loaded from (0644 for a new one).
func (f *File) Save(path string) error {
	data, err := f.Bytes()
	if err != nil {
		return err
	}
	if err := fsutil.AtomicWrite(path, data, f.mode); err != nil {
		return errs.Failure(errs.CodeFailure, "write "+path, err)
	}
	return nil
}

// Equal reports whether on, the bytes of a file on disk, are what Bytes
// would write. Syncs use it to skip a write.
func (f *File) Equal(on []byte) bool {
	data, err := f.Bytes()
	return err == nil && bytes.Equal(data, on)
}
