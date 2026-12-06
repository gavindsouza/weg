// Package state reads and writes a project's .weg/state.json.
//
// The file records only what weg owns: the sites it created and a Frappe
// version change that is in progress. Update holds .weg/state.lock across
// the whole load, change and save, so two weg processes never lose each
// other's changes.
package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
)

// Version is the format version this package reads and writes.
const Version = 1

// State is the content of .weg/state.json.
type State struct {
	Version int `json:"version"`
	// Sites names the sites weg created.
	Sites []string `json:"sites,omitempty"`
	// VersionChange is the Frappe version change in progress, if any.
	VersionChange *VersionChange `json:"version_change,omitempty"`
}

// VersionChange records a Frappe version change while it runs, so an
// interrupted change can be resumed or rolled back.
type VersionChange struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Done names the steps already completed.
	Done []string `json:"done,omitempty"`
	// Backups maps a site to the path of its backup.
	Backups map[string]string `json:"backups,omitempty"`
	// Apps maps an app to where it was before the change.
	Apps map[string]AppRef `json:"apps,omitempty"`
}

// AppRef is the branch and commit an app was on.
type AppRef struct {
	Branch string `json:"branch"`
	Commit string `json:"commit"`
}

// name is how messages refer to the file.
const name = ".weg/state.json"

func path(dir string) string {
	return filepath.Join(dir, ".weg", "state.json")
}

func lockPath(dir string) string {
	return filepath.Join(dir, ".weg", "state.lock")
}

// Load reads the .weg/state.json of the project at dir. A missing file is an
// empty State of the current version. A key State does not know, a file the
// legacy engine wrote or a newer format version fails with a config error.
func Load(dir string) (*State, error) {
	data, err := os.ReadFile(path(dir))
	if errors.Is(err, os.ErrNotExist) {
		return &State{Version: Version}, nil
	}
	if err != nil {
		return nil, errs.Failure(errs.CodeConfig, "read "+name, err)
	}
	return decode(data)
}

func decode(data []byte) (*State, error) {
	var head struct {
		Version json.RawMessage `json:"version"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, errs.Failure(errs.CodeConfig, "parse "+name, err)
	}
	// The legacy engine writes its version as a string.
	if bytes.HasPrefix(head.Version, []byte(`"`)) {
		return nil, errs.Failure(errs.CodeConfig,
			name+" was written by the legacy engine and cannot be read here", nil)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var s State
	if err := dec.Decode(&s); err != nil {
		return nil, errs.Failure(errs.CodeConfig, "parse "+name, err)
	}
	if s.Version != Version {
		return nil, errs.Failure(errs.CodeConfig,
			name+" has format version "+strconv.Itoa(s.Version)+", this weg reads "+strconv.Itoa(Version), nil)
	}
	return &s, nil
}

// Update loads the state of the project at dir, passes it to fn and saves
// the result, holding .weg/state.lock throughout. Nothing is written when fn
// fails.
func Update(dir string, fn func(*State) error) (err error) {
	lock, err := fsutil.Lock(lockPath(dir))
	if err != nil {
		return errs.Failure(errs.CodeFailure, "lock "+name, err)
	}
	defer func() {
		if uerr := lock.Unlock(); uerr != nil {
			err = errors.Join(err, errs.Failure(errs.CodeFailure, "unlock "+name, uerr))
		}
	}()
	s, err := Load(dir)
	if err != nil {
		return err
	}
	if err = fn(s); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return errs.Failure(errs.CodeFailure, "encode "+name, err)
	}
	if err = fsutil.AtomicWrite(path(dir), append(data, '\n'), 0o644); err != nil {
		return errs.Failure(errs.CodeFailure, "write "+name, err)
	}
	return nil
}
