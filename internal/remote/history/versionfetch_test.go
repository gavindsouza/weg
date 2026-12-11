package history

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/remote/site"
)

// buildVersionFilters gates the incremental pull: a zero window fetches the
// full history (clone); bounds are sent in the site's time zone, because
// Version.creation is naive site-local time, and keep microseconds so a
// record from earlier in the last sync's second is not fetched again.
func TestBuildVersionFilters(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	since := time.Date(2026, 10, 20, 5, 30, 35, 288949976, time.UTC)
	until := time.Date(2026, 10, 21, 5, 17, 30, 0, time.UTC)
	winter := time.Date(2026, 11, 2, 5, 30, 0, 0, time.UTC)

	tests := []struct {
		name   string
		window HistoryWindow
		want   []any
	}{
		{
			name:   "zero window fetches full history",
			window: HistoryWindow{},
			want:   []any{[]any{"Version", "ref_doctype", "=", "Server Script"}},
		},
		{
			name:   "no location means UTC",
			window: HistoryWindow{Since: since},
			want: []any{
				[]any{"Version", "ref_doctype", "=", "Server Script"},
				[]any{"Version", "creation", ">", "2026-10-20 05:30:35.288949"},
			},
		},
		{
			name:   "summer time bounds in site time",
			window: HistoryWindow{Since: since, Until: until, Location: berlin},
			want: []any{
				[]any{"Version", "ref_doctype", "=", "Server Script"},
				[]any{"Version", "creation", ">", "2026-10-20 07:30:35.288949"},
				[]any{"Version", "creation", "<=", "2026-10-21 07:17:30.000000"},
			},
		},
		{
			name:   "winter time offset",
			window: HistoryWindow{Since: winter, Location: berlin},
			want: []any{
				[]any{"Version", "ref_doctype", "=", "Server Script"},
				[]any{"Version", "creation", ">", "2026-11-02 06:30:00.000000"},
			},
		},
		{
			name:   "clone bounded above only",
			window: HistoryWindow{Until: until, Location: berlin},
			want: []any{
				[]any{"Version", "ref_doctype", "=", "Server Script"},
				[]any{"Version", "creation", "<=", "2026-10-21 07:17:30.000000"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildVersionFilters("Server Script", tt.window)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("filters =\n  %v\nwant\n  %v", got, tt.want)
			}
		})
	}
}

// The window parses naive Frappe datetimes as site time and excludes what
// the previous pull already covered (at or before since) and what the next
// one will cover (after until).
func TestHistoryWindow_ParseAndContains(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	w := HistoryWindow{
		Since:    time.Date(2026, 10, 20, 5, 30, 35, 288949976, time.UTC),
		Until:    time.Date(2026, 10, 21, 5, 17, 30, 0, time.UTC),
		Location: berlin,
	}
	tests := []struct {
		creation string
		want     bool
		offset   string
	}{
		{"2026-10-20 07:30:35.100000", false, "+02:00"}, // same second, before since
		{"2026-10-20 07:30:35.288949", false, "+02:00"}, // equal (truncated to µs) -> covered
		{"2026-10-20 07:30:35.288950", true, "+02:00"},
		{"2026-10-20 06:50:00", false, "+02:00"}, // the hour weg used to replay again
		{"2026-10-21 07:17:30", true, "+02:00"},  // until is inclusive
		{"2026-10-21 07:17:30.000001", false, "+02:00"},
		{"2026-10-20T12:00:00", true, "+02:00"},
	}
	for _, tt := range tests {
		t.Run(tt.creation, func(t *testing.T) {
			at, ok := w.ParseSiteTime(tt.creation)
			if !ok {
				t.Fatalf("ParseSiteTime(%q) failed", tt.creation)
			}
			if got := at.Format("-07:00"); got != tt.offset {
				t.Errorf("offset = %s, want %s", got, tt.offset)
			}
			if got := w.Contains(at); got != tt.want {
				t.Errorf("Contains(%s) = %v, want %v", at, got, tt.want)
			}
		})
	}
	if _, ok := w.ParseSiteTime("not a time"); ok {
		t.Error("ParseSiteTime accepted garbage")
	}
}

// A staged cache is resumed only for the window it was fetched for: a cache
// left by a failed pull with another last_sync would otherwise make the
// cursors skip records of the new window.
func TestPrepareVersionCache(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	since := time.Date(2026, 10, 20, 5, 30, 35, 0, time.UTC)
	w := HistoryWindow{Since: since, Until: since.Add(24 * time.Hour), Location: berlin}

	tests := []struct {
		name     string
		next     HistoryWindow
		wantKept bool
	}{
		{"same window resumes", w, true},
		{"later until still resumes", HistoryWindow{Since: since, Until: since.Add(48 * time.Hour), Location: berlin}, true},
		{"other since resets", HistoryWindow{Since: since.Add(time.Hour), Location: berlin}, false},
		{"other zone resets", HistoryWindow{Since: since}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "versions")
			if err := prepareVersionCache(dir, w); err != nil {
				t.Fatal(err)
			}
			staged := filepath.Join(dir, "server_script.jsonl")
			writeFixture(t, staged, "{}\n")

			if err := prepareVersionCache(dir, tt.next); err != nil {
				t.Fatal(err)
			}
			_, err := os.Stat(staged)
			if kept := err == nil; kept != tt.wantKept {
				t.Fatalf("staged records kept = %v, want %v", kept, tt.wantKept)
			}
		})
	}

	// A cache without a marker (older weg) is never resumed.
	dir := filepath.Join(t.TempDir(), "versions")
	if err := fsutil.MkdirAll(dir); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(dir, "x.jsonl"), "{}\n")
	if err := prepareVersionCache(dir, w); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "x.jsonl")); err == nil {
		t.Fatal("unmarked cache was resumed")
	}
}

func TestTruncateJSONL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "v.jsonl")
	// 3 complete lines + a partial trailing line (crash mid-write).
	writeFixture(t, path, "a\nb\nc\npar")

	// Cursor acknowledged only 2 records → realign to 2 lines.
	if err := truncateJSONL(path, 2); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "a\nb\n" {
		t.Fatalf("got %q, want %q", got, "a\nb\n")
	}
}

func TestTruncateJSONL_NoopCases(t *testing.T) {
	dir := t.TempDir()

	// Missing file, n==0: no error, no file created.
	if err := truncateJSONL(filepath.Join(dir, "absent.jsonl"), 0); err != nil {
		t.Fatalf("missing file: %v", err)
	}

	// Cursor >= lines present: keep everything.
	path := filepath.Join(dir, "v.jsonl")
	writeFixture(t, path, "a\nb\n")
	if err := truncateJSONL(path, 5); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "a\nb\n" {
		t.Fatalf("over-truncated: %q", got)
	}
}

// A cursor records the keyset a stream reached and its record count.
func TestCursorRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v.cursor")
	if got := readCursor(path); got.total != 0 || got.creation != "" {
		t.Fatalf("absent cursor = %+v, want the start", got)
	}
	want := versionCursor{keyset: keyset{creation: "2026-10-20 10:01:39.000000", atCreation: 2}, total: 342}
	if err := writeCursor(path, want); err != nil {
		t.Fatal(err)
	}
	if got := readCursor(path); !reflect.DeepEqual(got, want) {
		t.Fatalf("round-trip = %+v, want %+v", got, want)
	}
}

// A torn cursor write (possible before writeCursor became atomic via
// fsutil.AtomicWrite) leaves an empty or garbage cursor file, and an older
// weg wrote a bare count. Resume semantics require that such a cursor reads
// as the start so the JSONL is truncated to zero and the whole stream is
// refetched — the pipeline restarts cleanly instead of trusting a corrupt
// offset and skipping records.
func TestReadCursor_TornWriteResumesFromZero(t *testing.T) {
	dir := t.TempDir()

	cases := map[string]string{
		"empty":         "",                                   // torn write: file created, contents never landed
		"garbage":       "abc",                                // partial/corrupt contents
		"negative":      "\t-5\t3\n",                          // never valid
		"count only":    "342\n",                              // an older weg's cursor
		"taken no time": "\t2\t5\n",                           // rows taken at no creation
		"more taken":    "2026-10-20 10:00:00.000000\t5\t3\n", // more taken at one time than in all
	}
	for name, contents := range cases {
		t.Run(name, func(t *testing.T) {
			cursorPath := filepath.Join(dir, name+".cursor")
			writeFixture(t, cursorPath, contents)
			if got := readCursor(cursorPath); !reflect.DeepEqual(got, versionCursor{}) {
				t.Fatalf("readCursor(%q) = %+v, want the start", contents, got)
			}
		})
	}

	// With the cursor read as the start, resume must discard everything
	// already staged: truncateJSONL(path, 0) empties the JSONL so the refetch
	// starts from a clean slate (cursor never lags behind data on disk).
	jsonlPath := filepath.Join(dir, "v.jsonl")
	writeFixture(t, jsonlPath, "{\"name\":\"a\"}\n{\"name\":\"b\"}\n")
	if err := truncateJSONL(jsonlPath, 0); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(jsonlPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("JSONL not emptied on zero-cursor resume: %q", got)
	}
}

// writeCursor must be atomic: after a successful write the cursor is never
// observed empty, and a rewrite replaces the value completely.
func TestWriteCursor_AtomicOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v.cursor")

	if err := writeCursor(path, versionCursor{keyset: keyset{creation: "a", atCreation: 3}, total: 100}); err != nil {
		t.Fatal(err)
	}
	if err := writeCursor(path, versionCursor{total: 7}); err != nil {
		t.Fatal(err)
	}
	if got := readCursor(path); got.total != 7 || got.creation != "" || got.atCreation != 0 {
		t.Fatalf("cursor after overwrite = %+v, want a count of 7", got)
	}
	data, _ := os.ReadFile(path)
	if len(data) == 0 {
		t.Fatal("cursor file empty after write")
	}
}

func TestSlugifyDoctype(t *testing.T) {
	cases := map[string]string{"Custom Field": "custom_field", "DocType": "doctype", "Client Script": "client_script"}
	for in, want := range cases {
		if got := slugifyDoctype(in); got != want {
			t.Fatalf("slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

// writeFixture stages a file the way a fetch left it.
func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := fsutil.AtomicWrite(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeJSON answers a fake site request with v as JSON. It runs on the
// server's goroutine, so a failure is reported with t.Error.
func writeJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Error(err)
	}
}

// versionCreation is when the i-th Version of versionSite was made: each a
// second after the one before.
func versionCreation(i int) string {
	return fmt.Sprintf("2026-10-20 10:%02d:%02d.000000", i/60, i%60)
}

// versionSite serves total Server Script Version rows in creation order,
// from the creation a page's ">=" filter names on and without the names
// its "not in" filter lists, and none for any other doctype, and records
// each page's start.
func versionSite(t *testing.T, total int, starts *[]int) *Fetcher {
	t.Helper()
	return pruningVersionSite(t, total, starts, nil)
}

// pruningVersionSite is versionSite where the Versions prune(n) names are
// gone once the site has served its n-th Server Script page, as Frappe's
// log cleanup removes them.
func pruningVersionSite(t *testing.T, total int, starts *[]int, prune func(page int) []string) *Fetcher {
	t.Helper()
	var mu sync.Mutex
	gone := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		start, _ := strconv.Atoi(q.Get("limit_start"))
		size, _ := strconv.Atoi(q.Get("limit_page_length"))
		from, taken := keysetFilters(t, q)
		var rows []site.VersionRecord
		if strings.Contains(q.Get("filters"), `"Server Script"`) {
			mu.Lock()
			defer mu.Unlock()
			*starts = append(*starts, start)
			for i := range total {
				name := fmt.Sprintf("v%03d", i)
				if versionCreation(i) >= from && !taken[name] && !gone[name] {
					rows = append(rows, site.VersionRecord{
						Name: name, RefDoctype: "Server Script", Docname: "S", Creation: versionCreation(i),
					})
				}
			}
			rows = rows[min(start, len(rows)):min(start+size, len(rows))]
			if prune != nil {
				for _, name := range prune(len(*starts)) {
					gone[name] = true
				}
			}
		}
		writeJSON(t, w, map[string]any{"data": rows})
	}))
	t.Cleanup(srv.Close)
	return NewFetcher(site.NewClient(srv.URL, "k", "s"), site.NewSiteConfig(srv.URL, "test"))
}

// stagedNames reads the record names of a staged stream, in order.
func stagedNames(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if line == "" {
			continue
		}
		var rec site.VersionRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("staged line %q: %v", line, err)
		}
		names = append(names, rec.Name)
	}
	return names
}

// A fetch stages every page, one JSON object per line, moves the cursor
// after each page and reports the running count; a doctype with no records
// still gets an empty stream for the replay to read.
func TestFetchDoctypeVersionsStagesPages(t *testing.T) {
	var starts []int
	f := versionSite(t, 230, &starts)
	dir := t.TempDir()
	var counts []int
	progress := func(_ string, n int) { counts = append(counts, n) }

	if err := f.fetchDoctypeVersions(t.Context(), dir, "Server Script", HistoryWindow{}, progress); err != nil {
		t.Fatal(err)
	}
	names := stagedNames(t, versionJSONLPath(dir, "Server Script"))
	if len(names) != 230 || names[0] != "v000" || names[229] != "v229" {
		t.Fatalf("staged %d records (%v ... ), want v000 to v229", len(names), names[:min(3, len(names))])
	}
	want := versionCursor{keyset: keyset{creation: versionCreation(229), atCreation: 1}, total: 230}
	if got := readCursor(versionCursorPath(dir, "Server Script")); !reflect.DeepEqual(got, want) {
		t.Errorf("cursor = %+v, want %+v", got, want)
	}
	// Each page after the first starts at the last creation taken, less
	// the one row taken at it, and is read from its first row.
	if fmt.Sprint(starts) != "[0 0 0]" || fmt.Sprint(counts) != "[100 200 230]" {
		t.Errorf("page starts = %v, progress = %v; want [0 0 0], [100 200 230]", starts, counts)
	}

	if err := f.fetchDoctypeVersions(t.Context(), dir, "Report", HistoryWindow{}, nil); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(versionJSONLPath(dir, "Report")); err != nil || len(data) != 0 {
		t.Errorf("empty stream = %q, %v; want an empty file", data, err)
	}
}

// A resumed fetch drops the lines its cursor never acknowledged and asks
// only for the records after the cursor.
func TestFetchDoctypeVersionsResumesFromCursor(t *testing.T) {
	var starts []int
	f := versionSite(t, 230, &starts)
	dir := t.TempDir()
	var staged strings.Builder
	for i := range 100 {
		fmt.Fprintf(&staged, `{"name":"v%03d","creation":%q}`+"\n", i, versionCreation(i))
	}
	staged.WriteString(`{"name":"torn`)
	writeFixture(t, versionJSONLPath(dir, "Server Script"), staged.String())
	cur := versionCursor{keyset: keyset{creation: versionCreation(99), atCreation: 1}, total: 100}
	if err := writeCursor(versionCursorPath(dir, "Server Script"), cur); err != nil {
		t.Fatal(err)
	}

	if err := f.fetchDoctypeVersions(t.Context(), dir, "Server Script", HistoryWindow{}, nil); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(starts) != "[0 0]" {
		t.Errorf("page starts = %v, want [0 0]", starts)
	}
	names := stagedNames(t, versionJSONLPath(dir, "Server Script"))
	for i, n := range names {
		if want := fmt.Sprintf("v%03d", i); n != want {
			t.Fatalf("record %d = %s, want %s", i, n, want)
		}
	}
	if len(names) != 230 {
		t.Errorf("staged %d records, want 230", len(names))
	}
}

// A Version taken at the cursor's creation and pruned before the next
// page moves nothing: the next page leaves it out by name instead of
// skipping a count of rows, which would skip the first newer Version.
func TestFetchDoctypeVersionsKeepsTheRowAfterAPrunedCursorRow(t *testing.T) {
	var starts []int
	f := pruningVersionSite(t, 230, &starts, func(page int) []string {
		if page == 1 {
			return []string{"v099"} // the last row of the first page
		}
		return nil
	})
	dir := t.TempDir()

	if err := f.fetchDoctypeVersions(t.Context(), dir, "Server Script", HistoryWindow{}, nil); err != nil {
		t.Fatal(err)
	}
	names := stagedNames(t, versionJSONLPath(dir, "Server Script"))
	for i, n := range names {
		if want := fmt.Sprintf("v%03d", i); n != want {
			t.Fatalf("record %d = %s, want %s: the row after the pruned v099 was skipped", i, n, want)
		}
	}
	if len(names) != 230 {
		t.Errorf("staged %d records, want 230", len(names))
	}
}

// WindowEnd takes the newest Version or Deleted Document creation after
// since, read in the site's zone, or the site's own time when there is
// none or a list cannot be read, and never ends before since.
func TestWindowEnd(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	siteNow := time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC)
	since := time.Date(2026, 10, 20, 5, 0, 0, 0, time.UTC)
	tests := []struct {
		name              string
		version, deletion string // the newest row's creation; "" for none, "!" for a failed list
		since             time.Time
		want              time.Time
	}{
		{
			"newest version", "2026-10-20 10:15:00.123456", "2026-10-20 08:00:00.000000", since,
			time.Date(2026, 10, 20, 8, 15, 0, 123456000, time.UTC),
		},
		{
			"newest deletion", "2026-10-20 08:00:00.000000", "2026-10-20 10:30:00.000000", since,
			time.Date(2026, 10, 20, 8, 30, 0, 0, time.UTC),
		},
		{"no rows", "", "", since, siteNow},
		{"failed lists", "!", "!", since, siteNow},
		{"site clock before since", "", "", siteNow.Add(time.Hour), siteNow.Add(time.Hour)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Date", siteNow.Format(http.TimeFormat))
				q := r.URL.Query()
				newest := map[string]string{
					"/api/resource/Version": tt.version, "/api/resource/Deleted Document": tt.deletion,
				}[r.URL.Path]
				switch {
				case servePresence(t, w, r):
					return
				case r.URL.Path == "/api/method/frappe.ping":
					writeJSON(t, w, map[string]any{"message": "pong"})
					return
				case q.Get("order_by") != "creation desc" || q.Get("limit_page_length") != "1":
					t.Errorf("%s asked with order %q, length %q", r.URL.Path, q.Get("order_by"), q.Get("limit_page_length"))
				case !strings.Contains(q.Get("filters"), strconv.Quote(tt.since.In(berlin).Format(frappeFilterLayout))):
					t.Errorf("%s filters %s do not start after since in site time", r.URL.Path, q.Get("filters"))
				}
				if newest == "!" {
					w.WriteHeader(http.StatusForbidden)
					writeJSON(t, w, map[string]any{"exc_type": "PermissionError"})
					return
				}
				var rows []map[string]string
				if newest != "" {
					rows = append(rows, map[string]string{"creation": newest})
				}
				writeJSON(t, w, map[string]any{"data": rows})
			}))
			defer srv.Close()
			f := NewFetcher(site.NewClient(srv.URL, "k", "s"), site.NewSiteConfig(srv.URL, "test"))
			got, err := f.WindowEnd(t.Context(), HistoryWindow{Since: tt.since, Location: berlin})
			if err != nil || !got.Equal(tt.want) {
				t.Errorf("WindowEnd = %v, %v; want %v", got, err, tt.want)
			}
		})
	}
}
