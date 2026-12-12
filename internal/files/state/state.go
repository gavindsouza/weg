// Package state reads and writes a project's .weg/state.json.
//
// The file records only what weg owns: the sites and apps it created, the
// fingerprints that make a second sync a no-op and a Frappe version change
// that is in progress. Update holds .weg/run/state.lock across the whole
// load, change and save, so two weg processes never lose each other's
// changes. The lock sits under .weg/run, outside the tracked paths.
package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
)

// Version is the format version this package reads and writes.
const Version = 1

// State is the content of .weg/state.json.
type State struct {
	Version int `json:"version"`
	// Frappe is the Frappe major the environment was last built for.
	Frappe string `json:"frappe,omitempty"`
	// Sites names the sites weg created.
	Sites []string `json:"sites,omitempty"`
	// Apps names the apps weg fetched.
	Apps []string `json:"apps,omitempty"`
	// SiteApps maps a site to the apps weg installed on it.
	SiteApps map[string][]string `json:"site_apps,omitempty"`
	// Env fingerprints what the environment holds.
	Env *Env `json:"env,omitempty"`
	// VersionChange is the Frappe version change in progress, if any.
	VersionChange *VersionChange `json:"version_change,omitempty"`
}

// Env records what the environment was built from, so sync can tell that
// nothing changed. Each map takes an app to the commit it was handled at.
type Env struct {
	// Python is the Python version of the virtual environment.
	Python string `json:"python,omitempty"`
	// Installed holds the commits whose Python packages are installed.
	Installed map[string]string `json:"installed,omitempty"`
	// NodeInstalled holds the commits whose Node packages are installed.
	NodeInstalled map[string]string `json:"node_installed,omitempty"`
	// Built holds the commits whose assets are built.
	Built map[string]string `json:"built,omitempty"`
}

// VersionChange records a Frappe version change while it runs, so an
// interrupted change can be resumed or rolled back.
type VersionChange struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Done names the steps already completed.
	Done []string `json:"done,omitempty"`
	// Backups maps a site to its backup.
	Backups map[string]Backup `json:"backups,omitempty"`
	// Apps maps an app to where it was before the change.
	Apps map[string]AppRef `json:"apps,omitempty"`
	// FlowServerExisted records that a Flow server was present before the
	// change, so the restore path knows to bring it back.
	FlowServerExisted bool `json:"flow_server_existed,omitempty"`
	// AwaitingRestore names the sites whose restore is still to run.
	AwaitingRestore []string `json:"awaiting_restore,omitempty"`
	// Completed marks a change whose every step has run.
	Completed bool `json:"completed,omitempty"`
}

// Backup is the set of files weg took of one site.
type Backup struct {
	Dir          string `json:"dir"`
	Database     string `json:"database,omitempty"`
	PublicFiles  string `json:"public_files,omitempty"`
	PrivateFiles string `json:"private_files,omitempty"`
	SiteConfig   string `json:"site_config,omitempty"`
}

// ForgetSite removes name from Sites and drops what was recorded for it.
func (s *State) ForgetSite(name string) {
	s.Sites = slices.DeleteFunc(s.Sites, func(n string) bool { return n == name })
	delete(s.SiteApps, name)
	if len(s.SiteApps) == 0 {
		s.SiteApps = nil
	}
}

// ForgetApp removes name from Apps, from every site's app list and from the
// environment's fingerprints.
func (s *State) ForgetApp(name string) {
	s.Apps = slices.DeleteFunc(s.Apps, func(n string) bool { return n == name })
	for site, apps := range s.SiteApps {
		if apps = slices.DeleteFunc(apps, func(n string) bool { return n == name }); len(apps) == 0 {
			delete(s.SiteApps, site)
		} else {
			s.SiteApps[site] = apps
		}
	}
	if len(s.SiteApps) == 0 {
		s.SiteApps = nil
	}
	if s.Env != nil {
		delete(s.Env.Installed, name)
		delete(s.Env.NodeInstalled, name)
		delete(s.Env.Built, name)
	}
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
	return filepath.Join(dir, ".weg", "run", "state.lock")
}

// Load reads the .weg/state.json of the project at dir. A missing file is an
// empty State of the current version. A key State does not know or a newer
// format version fails with a config error; a file the legacy engine wrote
// fails with code legacy_state and names weg init.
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
		return nil, errs.Failure(errs.CodeLegacyState,
			name+" was written by the legacy engine and cannot be read here; run `weg init` to record "+
				"the bench again (the old file is kept as .weg/state.legacy.json)", nil)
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
// the result, holding .weg/run/state.lock throughout. Nothing is written when fn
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
