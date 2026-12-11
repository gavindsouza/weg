package credtoml

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
)

// Store names. An empty store means StoreFile, which is how every entry
// written before stores were recorded reads.
const (
	StoreFile    = "file"
	StoreKeyring = "keyring"
)

// Entry is one site's credentials and the store that holds its secret.
type Entry struct {
	APIKey    string `toml:"api_key,omitempty"`
	APISecret string `toml:"api_secret,omitempty"`
	Username  string `toml:"username,omitempty"`
	Password  string `toml:"password,omitempty"`
	Store     string `toml:"store,omitempty"`
}

// File is the global credentials file: the configured default store and one
// entry per site host.
type File struct {
	Store string           `toml:"store,omitempty"`
	Sites map[string]Entry `toml:"site"`
}

// Read decodes the global credentials file at path. A missing file reads as
// an empty File. Top-level keys and tables it does not know, such as those
// left by older commands, are ignored.
func Read(path string) (File, error) {
	f, _, err := load(path)
	return f, err
}

// UpdateSite replaces the entry for host with the one fn returns, or removes
// it when fn reports false. It holds a lock on the file for the whole
// read-modify-write, so concurrent updates of different hosts all survive,
// and it keeps every other key and table. The file is written with mode 0600.
func UpdateSite(path, host string, fn func(old Entry, found bool) (Entry, bool, error)) error {
	return update(path, func(doc map[string]any, f File) (bool, error) {
		old, found := f.Sites[host]
		e, keep, err := fn(old, found)
		if err != nil {
			return false, err
		}
		if keep {
			if err := checkStore(path, e.Store, "site "+host); err != nil {
				return false, err
			}
		}
		sites, _ := doc["site"].(map[string]any)
		switch {
		case keep:
			if sites == nil {
				sites = map[string]any{}
				doc["site"] = sites
			}
			sites[host] = e
		case found:
			delete(sites, host)
			if len(sites) == 0 {
				delete(doc, "site")
			}
		default:
			return false, nil
		}
		return true, nil
	})
}

// SetStore sets the configured default store, or removes it when store is
// empty, and keeps every other key and table.
func SetStore(path, store string) error {
	if err := checkStore(path, store, "the top level"); err != nil {
		return err
	}
	return update(path, func(doc map[string]any, _ File) (bool, error) {
		if store == "" {
			delete(doc, "store")
		} else {
			doc["store"] = store
		}
		return true, nil
	})
}

// exportPath returns the credentials file of the export at dir.
func exportPath(dir string) string {
	return filepath.Join(dir, ".weg", "credentials.toml")
}

type exportFile struct {
	Auth *Entry `toml:"auth"`
}

// exportAuth is how WriteExport encodes [auth]: the shape earlier releases
// wrote, empty username and password included, so an export's file reads the
// same whichever release wrote it.
type exportAuth struct {
	APIKey    string `toml:"api_key"`
	APISecret string `toml:"api_secret"`
	Username  string `toml:"username"`
	Password  string `toml:"password"`
	Store     string `toml:"store,omitempty"`
}

// ReadExport reads the [auth] table of the export-local .weg/credentials.toml
// at dir. It reports false when the file or the table is missing.
func ReadExport(dir string) (Entry, bool, error) {
	path := exportPath(dir)
	data, err := readFile(path)
	if err != nil || data == nil {
		return Entry{}, false, err
	}
	var f exportFile
	md, err := toml.Decode(string(data), &f)
	if err != nil {
		return Entry{}, false, decodeError(path, err)
	}
	for _, k := range md.Undecoded() {
		if len(k) >= 2 && k[0] == "auth" {
			return Entry{}, false, unknownKey(path, "[auth]", k[1])
		}
	}
	if f.Auth == nil {
		return Entry{}, false, nil
	}
	if err := checkStore(path, f.Auth.Store, "[auth]"); err != nil {
		return Entry{}, false, err
	}
	return *f.Auth, true, nil
}

// WriteExport replaces the [auth] table of the export-local
// .weg/credentials.toml at dir and keeps every other table. Only the clone
// that creates the export writes it, so it takes no lock: a lock file would
// sit in the export's work tree and end up in its first commit.
func WriteExport(dir string, e Entry) error {
	if err := checkStore(exportPath(dir), e.Store, "[auth]"); err != nil {
		return err
	}
	return rewrite(exportPath(dir), func(doc map[string]any, _ File) (bool, error) {
		doc["auth"] = exportAuth(e)
		return true, nil
	})
}

// update runs one locked read-modify-write of the file at path. edit changes
// doc in place and reports whether there is anything to write.
func update(path string, edit func(doc map[string]any, f File) (bool, error)) (err error) {
	lock, err := fsutil.Lock(path + ".lock")
	if err != nil {
		return errs.Failure(errs.CodeFailure, "lock "+path, err)
	}
	defer func() {
		if uerr := lock.Unlock(); uerr != nil {
			err = errors.Join(err, errs.Failure(errs.CodeFailure, "unlock "+path, uerr))
		}
	}()
	return rewrite(path, edit)
}

// rewrite is the read-modify-write of update without the lock.
func rewrite(path string, edit func(doc map[string]any, f File) (bool, error)) error {
	f, doc, err := load(path)
	if err != nil {
		return err
	}
	changed, err := edit(doc, f)
	if err != nil || !changed {
		return err
	}
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(doc); err != nil {
		// An encoder error can quote a value, so its text stays out.
		return errs.Failure(errs.CodeFailure, "could not encode "+path, nil)
	}
	if err := fsutil.AtomicWrite(path, buf.Bytes(), 0o600); err != nil {
		return errs.Failure(errs.CodeFailure, "write "+path, err)
	}
	return nil
}

// load reads the file at path both as a typed File and as a generic document
// that keeps every key. A missing file gives empty values.
func load(path string) (File, map[string]any, error) {
	doc := map[string]any{}
	data, err := readFile(path)
	if err != nil || data == nil {
		return File{}, doc, err
	}
	if _, err = toml.Decode(string(data), &doc); err != nil {
		return File{}, nil, decodeError(path, err)
	}
	var f File
	md, err := toml.Decode(string(data), &f)
	if err != nil {
		return File{}, nil, decodeError(path, err)
	}
	for _, k := range md.Undecoded() {
		if len(k) >= 3 && k[0] == "site" {
			return File{}, nil, unknownKey(path, "site "+k[1], k[2])
		}
	}
	if err := checkStore(path, f.Store, "the top level"); err != nil {
		return File{}, nil, err
	}
	for host, e := range f.Sites {
		if err := checkStore(path, e.Store, "site "+host); err != nil {
			return File{}, nil, err
		}
	}
	return f, doc, nil
}

// readFile returns the content of path, or nil with no error when it is
// missing.
func readFile(path string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Clean(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errs.Failure(errs.CodeFailure, "read "+path, err)
	}
	return data, nil
}

// decodeError reports where a decode failed without the library's text, which
// can quote the offending value, and that value can be a secret.
func decodeError(path string, err error) error {
	var pe toml.ParseError
	if errors.As(err, &pe) {
		return errs.Failure(errs.CodeConfig, fmt.Sprintf("%s is not valid TOML near line %d", path, pe.Position.Line), nil)
	}
	return errs.Failure(errs.CodeConfig, path+" does not match the credentials file format", nil)
}

// unknownKey reports a key the format does not define. It names the key and
// never the value.
func unknownKey(path, where, key string) error {
	return errs.Failure(errs.CodeConfig, fmt.Sprintf("%s: unknown key %q in %s", path, key, where), nil)
}

// checkStore accepts an empty store or one of the known store names.
func checkStore(path, store, where string) error {
	switch store {
	case "", StoreFile, StoreKeyring:
		return nil
	}
	return errs.Failure(errs.CodeConfig,
		fmt.Sprintf("%s: key \"store\" in %s must be %q or %q", path, where, StoreFile, StoreKeyring), nil)
}
