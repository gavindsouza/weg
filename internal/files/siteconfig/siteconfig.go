// Package siteconfig reads and merges site_config.json and
// common_site_config.json.
//
// These files hold keys Frappe and the user add, and site_config.json holds
// the database password, so a merge keeps every key it does not manage and
// the file's mode.
package siteconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"reflect"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
)

// Read parses the file at path. A missing or blank file is an empty map.
// Numbers decode as json.Number, so large integers survive a round trip.
func Read(path string) (map[string]any, error) {
	cfg, _, err := read(path)
	return cfg, err
}

func read(path string) (map[string]any, []byte, error) {
	cfg := map[string]any{}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil, nil
	}
	if err != nil {
		return nil, nil, errs.Failure(errs.CodeConfig, "read "+path, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return cfg, data, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&cfg); err != nil {
		return nil, nil, errs.Failure(errs.CodeConfig, "parse "+path, err)
	}
	return cfg, data, nil
}

// Merge overlays managed onto the file at path and writes it when something
// differs. Keys not in managed are kept. An unparseable file is an error and
// is left alone. The write is atomic and keeps the file's mode (0644 for a
// new file).
func Merge(path string, managed map[string]any) (changed bool, err error) {
	cfg, on, err := read(path)
	if err != nil {
		return false, err
	}
	next := maps.Clone(cfg)
	maps.Copy(next, managed)
	if on != nil && sameValues(cfg, next) {
		return false, nil
	}
	data, err := json.MarshalIndent(next, "", "    ")
	if err != nil {
		return false, errs.Failure(errs.CodeFailure, "encode "+path, err)
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	if err := fsutil.AtomicWrite(path, append(data, '\n'), mode); err != nil {
		return false, errs.Failure(errs.CodeFailure, "write "+path, err)
	}
	return true, nil
}

// sameValues compares two configs by their JSON form, so a managed int and
// a json.Number read back from disk are equal.
func sameValues(a, b map[string]any) bool {
	ja, err := json.Marshal(a)
	if err != nil {
		return false
	}
	jb, err := json.Marshal(b)
	if err != nil {
		return false
	}
	var va, vb any
	if json.Unmarshal(ja, &va) != nil || json.Unmarshal(jb, &vb) != nil {
		return false
	}
	return reflect.DeepEqual(va, vb)
}

// Copy copies the file at src to dst atomically, keeping src's mode.
func Copy(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return errs.Failure(errs.CodeFailure, "read "+src, err)
	}
	st, err := os.Stat(src)
	if err != nil {
		return errs.Failure(errs.CodeFailure, "stat "+src, err)
	}
	if err := fsutil.AtomicWrite(dst, data, st.Mode().Perm()); err != nil {
		return errs.Failure(errs.CodeFailure, "write "+dst, err)
	}
	return nil
}
