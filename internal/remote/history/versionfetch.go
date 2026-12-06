/*
Copyright © 2025 Gavin <me@gavv.in>

Parallel, resumable fetch of Version records to disk as per-doctype JSONL.

Each versioned doctype is paginated on its own goroutine and streamed to
.weg/tmp/versions/<slug>.jsonl, with a <slug>.cursor recording the keyset
reached and how many records have been durably written. Memory stays flat
(one page per doctype); a crash resumes from the cursor instead of
refetching.
*/

package history

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gavindsouza/weg/internal/fsutil"

	"github.com/gavindsouza/weg/internal/remote/site"
)

// frappeFilterLayout keeps microseconds in Version filters: Version.creation
// carries them, so a whole-second bound would let a record from earlier in
// the same second as the last sync through again.
const frappeFilterLayout = "2006-01-02 15:04:05.000000"

// versionPageSize is the number of Version rows fetched per request.
const versionPageSize = 100

// versionFetchFields are the Version columns we stage.
var versionFetchFields = []string{"name", "ref_doctype", "docname", "owner", "creation", "data"}

// windowMarkerFile records which window a staged version cache was fetched
// for, so a cache left by an interrupted pull is only resumed for that window.
const windowMarkerFile = "window"

// HistoryWindow bounds the Version records a history replay covers.
//
// Frappe stores Version.creation as naive wall-clock time in the site's time
// zone (System Settings), so the bounds are converted to that zone for the
// API filter, and replayed commits are dated in it. The hour repeated when
// daylight saving ends is ambiguous in that form; it is read as its first
// occurrence, as the site's own filters do.
type HistoryWindow struct {
	Since    time.Time      // exclusive lower bound; zero replays from the beginning (clone)
	Until    time.Time      // inclusive upper bound; zero means no upper bound
	Location *time.Location // the site's time zone; nil means UTC
}

func (w HistoryWindow) location() *time.Location {
	if w.Location == nil {
		return time.UTC
	}
	return w.Location
}

// ParseSiteTime parses a naive Frappe datetime as the site's local time.
func (w HistoryWindow) ParseSiteTime(s string) (time.Time, bool) {
	return parseFrappeTime(s, w.location())
}

// Contains reports whether t falls inside the window.
func (w HistoryWindow) Contains(t time.Time) bool {
	if !w.Since.IsZero() && !t.After(w.Since) {
		return false
	}
	if !w.Until.IsZero() && t.After(w.Until) {
		return false
	}
	return true
}

// cacheFormat leads the window marker: a cache staged with cursors of
// another form is discarded rather than resumed.
const cacheFormat = "v2"

// marker identifies the window's fetch filter for the resume cache. Until is
// left out on purpose: raising it only appends records, so a cache fetched
// with an earlier Until is still a valid prefix.
func (w HistoryWindow) marker() string {
	since := "-"
	if !w.Since.IsZero() {
		since = w.Since.UTC().Format(time.RFC3339Nano)
	}
	return cacheFormat + " " + since + " " + w.location().String() + "\n"
}

// WindowEnd returns where a window starting at w.Since ends, by the site's
// clock: the creation time of the newest Version or Deleted Document row
// of the enabled doctypes after w.Since, read in w.Location, or the site's
// own time when there is none. It is never before w.Since. A list the site
// does not answer counts as having no row, since the site's time is a sound
// end too. Taken before the fetch, it leaves a change made while the fetch
// runs to the next pull.
func (f *Fetcher) WindowEnd(ctx context.Context, w HistoryWindow) (time.Time, error) {
	var newest time.Time
	f.checkPresence(ctx)
	if doctypes := f.enabledVersionedDoctypes(); len(doctypes) > 0 {
		for _, list := range []struct{ doctype, field string }{
			{"Version", "ref_doctype"}, {"Deleted Document", "deleted_doctype"},
		} {
			if t, ok := f.newestCreation(ctx, list.doctype, list.field, doctypes, w); ok && t.After(newest) {
				newest = t
			}
		}
	}
	if newest.IsZero() {
		var err error
		if newest, err = f.Client.ServerTime(ctx); err != nil {
			return time.Time{}, err
		}
	}
	if newest.Before(w.Since) {
		return w.Since, nil
	}
	return newest, nil
}

// newestCreation returns the creation time of doctype's newest row whose
// field is one of doctypes and that is newer than w.Since.
func (f *Fetcher) newestCreation(
	ctx context.Context, doctype, field string, doctypes []string, w HistoryWindow,
) (time.Time, bool) {
	filters := []any{[]any{doctype, field, "in", doctypes}}
	if !w.Since.IsZero() {
		filters = append(filters, []any{doctype, "creation", ">", w.Since.In(w.location()).Format(frappeFilterLayout)})
	}
	body, err := f.Client.GetListPage(ctx, doctype, site.ListQuery{
		Filters: filters, Fields: []string{"creation"}, OrderBy: "creation desc", Length: 1,
	})
	if err != nil {
		return time.Time{}, false
	}
	var page struct {
		Data []struct {
			Creation string `json:"creation"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &page) != nil || len(page.Data) == 0 {
		return time.Time{}, false
	}
	return w.ParseSiteTime(page.Data[0].Creation)
}

// parseFrappeTime parses a Frappe datetime ("2025-01-21 14:31:36.892644") in loc.
func parseFrappeTime(s string, loc *time.Location) (time.Time, bool) {
	for _, layout := range []string{
		"2006-01-02 15:04:05.999999999",
		"2006-01-02T15:04:05.999999999",
	} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// FetchVersionsToDisk fetches Version history for all config-enabled doctypes
// into tmpDir as JSONL, in parallel, resuming from any existing cursors. The
// first failure cancels the remaining fetchers at their next page boundary.
// progress is called (may be nil) with the running record count per doctype.
//
// window restricts the fetch to Version records created inside it; the zero
// window fetches the full history (clone). A cache staged for a different
// lower bound or time zone is discarded rather than resumed.
func (f *Fetcher) FetchVersionsToDisk(
	ctx context.Context, tmpDir string, window HistoryWindow, progress func(doctype string, total int),
) error {
	if err := prepareVersionCache(tmpDir, window); err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	f.checkPresence(ctx)
	doctypes := f.enabledVersionedDoctypes()
	errs := make([]error, len(doctypes))
	done := make(chan int, len(doctypes))

	for i, dt := range doctypes {
		go func(i int, dt string) {
			errs[i] = f.fetchDoctypeVersions(ctx, tmpDir, dt, window, progress)
			if errs[i] != nil {
				cancel()
			}
			done <- i
		}(i, dt)
	}
	for range doctypes {
		<-done
	}
	return errors.Join(errs...)
}

// prepareVersionCache creates tmpDir and makes sure any staged records in it
// were fetched for the same window; otherwise their cursors would skip
// records of the new window.
func prepareVersionCache(tmpDir string, window HistoryWindow) error {
	markerPath := filepath.Join(tmpDir, windowMarkerFile)
	want := window.marker()
	if got, err := os.ReadFile(filepath.Clean(markerPath)); err != nil || string(got) != want {
		if err := fsutil.RemoveAll(tmpDir); err != nil {
			return fmt.Errorf("reset version cache: %w", err)
		}
	}
	if err := fsutil.MkdirAll(tmpDir); err != nil {
		return err
	}
	return fsutil.AtomicWrite(markerPath, []byte(want), 0o644)
}

// versionJSONLPath / versionCursorPath give the on-disk staging paths for a doctype.
func versionJSONLPath(tmpDir, doctype string) string {
	return filepath.Join(tmpDir, slugifyDoctype(doctype)+".jsonl")
}

func versionCursorPath(tmpDir, doctype string) string {
	return filepath.Join(tmpDir, slugifyDoctype(doctype)+".cursor")
}

// fetchDoctypeVersions stages one doctype's Version records, a page at a
// time in creation order, resuming after the records its cursor
// acknowledges. Each page starts at the cursor's creation, so a Version
// pruned or added before it shifts nothing.
func (f *Fetcher) fetchDoctypeVersions(
	ctx context.Context, tmpDir, doctype string, window HistoryWindow, progress func(string, int),
) error {
	jsonlPath := versionJSONLPath(tmpDir, doctype)
	cursorPath := versionCursorPath(tmpDir, doctype)

	cur, err := resumeStream(jsonlPath, cursorPath)
	if err != nil {
		return fmt.Errorf("%s: %w", doctype, err)
	}

	// A cancelled ctx means another fetcher failed; its error carries the cause.
	for ctx.Err() == nil {
		filters, skip := cur.page("Version", buildVersionFilters(doctype, window))
		page, err := f.getVersionPage(ctx, filters, skip)
		if err != nil {
			return fmt.Errorf("%s: %w", doctype, err)
		}
		if err := stagePage(jsonlPath, cursorPath, &cur, page); err != nil {
			return fmt.Errorf("%s: %w", doctype, err)
		}
		if progress != nil {
			progress(doctype, cur.total)
		}
		if len(page) < versionPageSize {
			return nil
		}
	}
	return nil
}

// resumeStream returns the cursor a stream resumes from. It trusts the
// cursor and discards any JSONL written past it (a crash may have flushed
// rows the cursor never acknowledged), and makes sure the stream exists:
// the replay reads every doctype's stream, even one no page came back for.
func resumeStream(jsonlPath, cursorPath string) (versionCursor, error) {
	cur := readCursor(cursorPath)
	if err := truncateJSONL(jsonlPath, cur.total); err != nil {
		return cur, fmt.Errorf("resume truncate: %w", err)
	}
	if cur.atCreation > 0 {
		taken, err := stagedAt(jsonlPath, cur.creation)
		if err != nil {
			return cur, fmt.Errorf("resume: %w", err)
		}
		cur.taken = taken
	}
	return cur, fsutil.AppendSync(jsonlPath, nil, 0o644)
}

// stagePage appends the rows of page the cursor has not taken to the
// stream, then moves the cursor past them.
func stagePage(jsonlPath, cursorPath string, cur *versionCursor, page []site.VersionRecord) error {
	fresh := page[:0:0]
	for _, rec := range page {
		if cur.take(rec.Name, rec.Creation) {
			fresh = append(fresh, rec)
		}
	}
	if len(page) == versionPageSize && len(fresh) == 0 {
		return errNoProgress
	}
	if err := appendVersionPage(jsonlPath, fresh); err != nil {
		return err
	}
	cur.total += len(fresh)
	// Cursor written only after data is durable — JSONL never lags the cursor.
	if err := writeCursor(cursorPath, *cur); err != nil {
		return fmt.Errorf("cursor: %w", err)
	}
	return nil
}

// appendVersionPage appends one page of records to the stream at path, one
// JSON object per line, and syncs it before the caller moves the cursor.
func appendVersionPage(path string, page []site.VersionRecord) error {
	var buf bytes.Buffer
	for _, rec := range page {
		line, err := json.Marshal(rec)
		if err != nil {
			return fmt.Errorf("marshal record: %w", err)
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	if err := fsutil.AppendSync(path, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	return nil
}

// buildVersionFilters builds the Frappe filter list for a doctype's Version
// rows inside window. The bounds are converted to the site's time zone, since
// Version.creation is naive site-local time; the zero window returns the full
// history.
func buildVersionFilters(doctype string, window HistoryWindow) []any {
	filters := []any{[]any{"Version", "ref_doctype", "=", doctype}}
	loc := window.location()
	if !window.Since.IsZero() {
		filters = append(filters, []any{"Version", "creation", ">", window.Since.In(loc).Format(frappeFilterLayout)})
	}
	if !window.Until.IsZero() {
		filters = append(filters, []any{"Version", "creation", "<=", window.Until.In(loc).Format(frappeFilterLayout)})
	}
	return filters
}

// getVersionPage fetches one page of Version rows matching filters, skipping
// the first skip, ordered oldest first so the on-disk stream is sorted for
// the k-way merge.
func (f *Fetcher) getVersionPage(ctx context.Context, filters []any, skip int) ([]site.VersionRecord, error) {
	body, err := f.Client.GetListPage(ctx, "Version", site.ListQuery{
		Filters: filters,
		Fields:  versionFetchFields,
		OrderBy: "creation asc, name asc",
		Start:   skip,
		Length:  versionPageSize,
	})
	if err != nil {
		return nil, err
	}

	var result struct {
		Data []site.VersionRecord `json:"data"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("parse versions: %w", err)
	}
	return result.Data, nil
}

// slugifyDoctype turns a doctype name into a filesystem-safe stem.
func slugifyDoctype(doctype string) string {
	return strings.ToLower(strings.ReplaceAll(doctype, " ", "_"))
}

// truncateJSONL keeps the first n complete lines of path and drops the rest.
// Missing file with n==0 is a no-op. Used on resume to realign JSONL to cursor.
func truncateJSONL(path string, n int) error {
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read %s: %w", path, err)
	}

	offset, count := 0, 0
	for count < n {
		i := indexByteFrom(data, '\n', offset)
		if i < 0 {
			// Fewer complete lines than the cursor claims: keep what we have.
			return nil
		}
		offset = i + 1
		count++
	}
	if offset == len(data) {
		return nil
	}
	return fsutil.AtomicWrite(path, data[:offset], 0o644)
}

func indexByteFrom(b []byte, c byte, from int) int {
	for i := from; i < len(b); i++ {
		if b[i] == c {
			return i
		}
	}
	return -1
}
