/*
Copyright © 2025 Gavin <me@gavv.in>

Keyset paging of the rows a replay reads, Version and Deleted Document, in
creation order, and the cursor a staged Version stream resumes from.
*/

package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/remote/site"
)

// keyset is how far a list ordered by creation, then name, has been read:
// creation is the newest creation taken, atCreation how many rows with it
// were taken and taken their names. The next page asks for the rows from
// creation on, less the ones taken at it, from the list's start, so a row
// pruned or added before the cursor moves nothing, as it would move an
// offset; a taken row pruned at the cursor's own creation moves nothing
// either, as it would move a count of rows to skip. A row served again is
// still not taken twice.
type keyset struct {
	creation   string
	atCreation int
	taken      map[string]bool
}

// page returns filters narrowed to the rows from k's creation on, with
// doctype's creation field, and without the rows taken at it, by name.
// The rows taken all share that creation, so the name filter leaves every
// other row at it in, and the page is read from its first row.
func (k *keyset) page(doctype string, filters []any) []any {
	if k.creation == "" {
		return filters
	}
	out := append(slices.Clone(filters), []any{doctype, "creation", ">=", k.creation})
	if len(k.taken) == 0 {
		return out
	}
	names := make([]any, 0, len(k.taken))
	for _, name := range slices.Sorted(maps.Keys(k.taken)) {
		names = append(names, name)
	}
	return append(out, []any{doctype, "name", "not in", names})
}

// take records a served row and reports whether it is new to the list. A
// row older than the keyset's creation was passed already. Frappe datetime
// strings sort by time.
func (k *keyset) take(name, creation string) bool {
	switch {
	case creation < k.creation:
		return false
	case creation != k.creation:
		k.creation, k.atCreation, k.taken = creation, 0, nil
	case k.taken[name]:
		return false
	}
	if k.taken == nil {
		k.taken = map[string]bool{}
	}
	k.taken[name] = true
	k.atCreation++
	return true
}

// errNoProgress reports a full page that held only rows already taken:
// asking again would serve the same page.
var errNoProgress = errors.New("a full page held only rows already taken")

// versionCursor is a staged Version stream's keyset and how many records
// the stream holds.
type versionCursor struct {
	keyset
	total int
}

// readCursor returns the cursor recorded for a stream: its creation, the
// rows taken at it and the stream's record count, tab-separated. One that
// is absent or not in that form reads as the start.
func readCursor(path string) versionCursor {
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return versionCursor{}
	}
	parts := strings.Split(strings.TrimSuffix(string(data), "\n"), "\t")
	if len(parts) != 3 {
		return versionCursor{}
	}
	at, atErr := strconv.Atoi(parts[1])
	total, totalErr := strconv.Atoi(parts[2])
	if atErr != nil || totalErr != nil || at < 0 || total < at || (parts[0] == "") != (at == 0) {
		return versionCursor{}
	}
	return versionCursor{keyset: keyset{creation: parts[0], atCreation: at}, total: total}
}

// writeCursor persists the cursor atomically: a torn write would leave an
// empty cursor, and resume would truncate the JSONL to zero and refetch
// everything.
func writeCursor(path string, c versionCursor) error {
	line := fmt.Sprintf("%s\t%d\t%d\n", c.creation, c.atCreation, c.total)
	return fsutil.AtomicWrite(path, []byte(line), 0o644)
}

// stagedAt returns the names of the records in the stream at path created
// at creation: on resume, the rows the cursor took at its creation.
func stagedAt(path, creation string) (map[string]bool, error) {
	file, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	defer func() { _ = file.Close() }() // read only: a close error loses nothing
	names := map[string]bool{}
	dec := json.NewDecoder(file)
	for {
		var rec site.VersionRecord
		switch err := dec.Decode(&rec); {
		case errors.Is(err, io.EOF):
			return names, nil
		case err != nil:
			return nil, fmt.Errorf("read %s: %w", path, err)
		case rec.Creation == creation:
			names[rec.Name] = true
		}
	}
}
