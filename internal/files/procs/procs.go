// Package procs reads and writes <bench>/.weg/run/procs.json, the record of
// the process groups one bench started.
//
// Each group carries the kernel start time of its leader, so a group number
// the system has since reused is told apart from the process weg started.
// Update holds .weg/run/procs.lock, which lives outside the tracked paths.
package procs

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
)

// Version is the format version this package reads and writes.
const Version = 1

// Record is the content of procs.json.
type Record struct {
	Version int `json:"version"`
	// Socket is the process-compose unix socket path.
	Socket string `json:"socket,omitempty"`
	// BootID identifies the boot the record was made in.
	BootID string `json:"boot_id,omitempty"`
	// Launcher is the group of the process-compose supervisor.
	Launcher Group `json:"launcher"`
	// Children are the process groups of the bench's own processes.
	Children  []Child `json:"children,omitempty"`
	StartedAt string  `json:"started_at,omitempty"`
}

// Group identifies a process group by its leader and the leader's start time.
type Group struct {
	Pid   int    `json:"pid"`
	Start uint64 `json:"start"`
}

// Child is one named process group. A Pid of 0 means it is still pending.
type Child struct {
	Name  string `json:"name"`
	Pid   int    `json:"pid"`
	Start uint64 `json:"start"`
}

const name = ".weg/run/procs.json"

func path(dir string) string { return filepath.Join(dir, ".weg", "run", "procs.json") }

func lockPath(dir string) string { return filepath.Join(dir, ".weg", "run", "procs.lock") }

// Load reads the record of the bench at dir. found is false, with no error,
// when there is no record. An unknown key or a different format version is a
// config error.
func Load(dir string) (rec *Record, found bool, err error) {
	data, err := os.ReadFile(path(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errs.Failure(errs.CodeConfig, "read "+name, err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var r Record
	if err := dec.Decode(&r); err != nil {
		return nil, false, errs.Failure(errs.CodeConfig, "parse "+name, err)
	}
	if r.Version != Version {
		return nil, false, errs.Failure(errs.CodeConfig,
			name+" has format version "+strconv.Itoa(r.Version)+", this weg reads "+strconv.Itoa(Version), nil)
	}
	return &r, true, nil
}

// Update loads the record (an empty one when there is none), passes it to fn
// and saves the result, holding procs.lock throughout. Nothing is written
// when fn fails.
func Update(dir string, fn func(*Record) error) (err error) {
	lock, err := fsutil.Lock(lockPath(dir))
	if err != nil {
		return errs.Failure(errs.CodeFailure, "lock "+name, err)
	}
	defer func() {
		if uerr := lock.Unlock(); uerr != nil {
			err = errors.Join(err, errs.Failure(errs.CodeFailure, "unlock "+name, uerr))
		}
	}()
	r, found, err := Load(dir)
	if err != nil {
		return err
	}
	if !found {
		r = &Record{}
	}
	if err = fn(r); err != nil {
		return err
	}
	r.Version = Version
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return errs.Failure(errs.CodeFailure, "encode "+name, err)
	}
	if err := fsutil.AtomicWrite(path(dir), append(data, '\n'), 0o644); err != nil {
		return errs.Failure(errs.CodeFailure, "write "+name, err)
	}
	return nil
}

// Remove deletes the record. A missing record is not an error.
func Remove(dir string) error {
	if err := fsutil.Remove(path(dir)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errs.Failure(errs.CodeFailure, "remove "+name, err)
	}
	return nil
}
