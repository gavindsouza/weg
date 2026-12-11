package history

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/site"
)

// currentEntity is a document the site exports now, under module Custom.
// A replay starts each document from its current state with the replayed
// changes undone, so a Version of a document the site neither exports nor
// deleted with its data known is not replayed.
func currentEntity(et site.EntityType, name string, data map[string]any) site.Entity {
	return site.Entity{Type: et, Name: name, Module: "Custom", Data: data, FilePath: export.FilePath(et, name, "Custom")}
}

// newTestFetcher builds a Fetcher with a default site config, no client and
// the field meta of the doctypes the tests replay already read: StreamHistory
// and enabledVersionedDoctypes then only touch f.Config and f.meta.
func newTestFetcher(t *testing.T) *Fetcher {
	t.Helper()
	return &Fetcher{Config: site.NewSiteConfig("https://test.example", "test"), meta: testMeta()}
}

// writeVersionJSONL stages version records for a doctype the way
// FetchVersionsToDisk would: one JSON object per line, oldest first.
func writeVersionJSONL(t *testing.T, tmpDir, doctype string, recs ...site.VersionRecord) {
	t.Helper()
	var b strings.Builder
	for _, r := range recs {
		line, err := json.Marshal(r)
		if err != nil {
			t.Fatalf("marshal record: %v", err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	if err := fsutil.AtomicWrite(versionJSONLPath(tmpDir, doctype), []byte(b.String()), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
}

// Default config ships with Notification (and Workspace) off, so the
// versioned-doctype list must exclude "Notification" — disabled entities are
// neither fetched nor replayed into history.
func TestEnabledVersionedDoctypes_DefaultExcludesNotification(t *testing.T) {
	f := newTestFetcher(t)

	got := f.enabledVersionedDoctypes()
	for _, dt := range got {
		if dt == "Notification" {
			t.Fatalf("Notification is disabled by default but present in %v", got)
		}
	}
	if len(got) != len(VersionedDoctypes())-1 {
		t.Fatalf("expected all versioned doctypes except Notification, got %v", got)
	}
}

// With every entity enabled, the filtered list matches VersionedDoctypes()
// exactly (same members, same order).
func TestEnabledVersionedDoctypes_AllEnabled(t *testing.T) {
	f := newTestFetcher(t)
	f.Config.Sync.Entities.Notification = true

	got := f.enabledVersionedDoctypes()
	want := VersionedDoctypes()
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

// StreamHistory happy path: version records staged across two doctypes must be
// emitted in global chronological order, with each commit carrying the
// forward-accumulated entity state at that point (earlier commits must not be
// mutated by later versions of the same entity). The documents are exported
// now, which the replay starts them from.
func TestStreamHistory_ChronologicalForwardStates(t *testing.T) {
	f := newTestFetcher(t)
	tmpDir := t.TempDir()

	writeVersionJSONL(t, tmpDir, "Client Script",
		site.VersionRecord{
			Name: "v1", RefDoctype: "Client Script", Docname: "My Script",
			Owner: "alice@example.com", Creation: "2024-01-01 00:00:00",
			Data: `{"changed":[["script","","console.log(1)"],["dt","","ToDo"]]}`,
		},
		site.VersionRecord{
			Name: "v3", RefDoctype: "Client Script", Docname: "My Script",
			Owner: "alice@example.com", Creation: "2024-01-03 00:00:00",
			Data: `{"changed":[["script","console.log(1)","console.log(2)"]]}`,
		},
	)
	writeVersionJSONL(t, tmpDir, "Server Script",
		site.VersionRecord{
			Name: "v2", RefDoctype: "Server Script", Docname: "Calc",
			Owner: "bob@example.com", Creation: "2024-01-02 00:00:00",
			Data: `{"changed":[["script","","x = 1"]]}`,
		},
	)

	users := map[string]site.UserInfo{
		"alice@example.com": {Email: "alice@example.com", FullName: "Alice Doe"},
	}

	entities := []site.Entity{
		currentEntity(site.EntityClientScript, "My Script", map[string]any{
			"name": "My Script", "script": "console.log(2)", "dt": "ToDo",
		}),
		currentEntity(site.EntityServerScript, "Calc", map[string]any{"name": "Calc", "script": "x = 1"}),
	}
	var commits []ReconstructedCommit
	res, err := f.StreamHistory(t.Context(), tmpDir, map[string]bool{}, entities, staticUsers(users), HistoryOptions{},
		func(c ReconstructedCommit) error {
			commits = append(commits, c)
			return nil
		})
	if err != nil {
		t.Fatalf("StreamHistory: %v", err)
	}
	seenPaths := res.SeenPaths

	// Global chronological order across both doctype streams.
	assertChronologicalOrder(t, commits, []string{"v1", "v2", "v3"})

	// States accumulate forward: v1 creates, v3 updates the same entity.
	if got := commits[0].Content["script"]; got != "console.log(1)" {
		t.Errorf("v1 content script = %v, want console.log(1)", got)
	}
	if got := commits[2].Content["script"]; got != "console.log(2)" {
		t.Errorf("v3 content script = %v, want console.log(2)", got)
	}
	// Fields untouched by v3 survive from v1 (forward accumulation, not replace).
	if got := commits[2].Content["dt"]; got != "ToDo" {
		t.Errorf("v3 content dt = %v, want ToDo (accumulated from v1)", got)
	}

	// Author resolution: known users get their full name, unknown ones a
	// name derived from the email.
	if commits[0].Author != "Alice Doe <alice@example.com>" {
		t.Errorf("author = %q, want resolved full name", commits[0].Author)
	}
	if !strings.Contains(commits[1].Author, "<bob@example.com>") {
		t.Errorf("author = %q, want fallback containing <bob@example.com>", commits[1].Author)
	}

	// Each document is written at its export path.
	for _, p := range []string{"custom/client_script/my_script.json", "custom/server_script/calc.json"} {
		if !seenPaths[p] {
			t.Errorf("seenPaths missing %s: %v", p, seenPaths)
		}
	}
	assertMessages(t, commits)
}

// assertChronologicalOrder checks that the commits replay exactly the named
// Versions, in that order, with timestamps that never go back.
func assertChronologicalOrder(t *testing.T, commits []ReconstructedCommit, wantOrder []string) {
	t.Helper()
	if len(commits) != len(wantOrder) {
		t.Fatalf("expected %d commits, got %d", len(wantOrder), len(commits))
	}
	got := make([]string, len(commits))
	for i, c := range commits {
		got[i] = c.VersionName
	}
	for i, want := range wantOrder {
		if commits[i].VersionName != want {
			t.Fatalf("commit order = %v, want %v", got, wantOrder)
		}
		if i > 0 && commits[i].Timestamp < commits[i-1].Timestamp {
			t.Fatalf("timestamps not chronological: %s before %s", commits[i-1].Timestamp, commits[i].Timestamp)
		}
	}
}

// assertMessages checks that every commit has a message.
func assertMessages(t *testing.T, commits []ReconstructedCommit) {
	t.Helper()
	for i, c := range commits {
		if c.Message == "" {
			t.Errorf("commit %d has empty message", i)
		}
	}
}

// A Version record whose data field is not valid JSON is dropped and named
// in the result, and the replay carries on with the next record: the bad
// record is permanent, so failing on it would block every later pull.
func TestStreamHistory_MalformedVersionData(t *testing.T) {
	f := newTestFetcher(t)
	tmpDir := t.TempDir()

	writeVersionJSONL(t, tmpDir, "Server Script",
		site.VersionRecord{
			Name: "v-bad", RefDoctype: "Server Script", Docname: "Broken",
			Owner: "a@example.com", Creation: "2024-01-01 00:00:00",
			Data: `{"changed":[["script"`, // truncated JSON
		},
		site.VersionRecord{
			Name: "v-good", RefDoctype: "Server Script", Docname: "Broken",
			Owner: "a@example.com", Creation: "2024-01-02 00:00:00",
			Data: `{"changed":[["script","","x = 1"]]}`,
		},
	)

	broken := currentEntity(site.EntityServerScript, "Broken", map[string]any{"name": "Broken", "script": "x = 1"})
	var commits []ReconstructedCommit
	res, err := f.StreamHistory(t.Context(), tmpDir, map[string]bool{}, []site.Entity{broken}, nil, HistoryOptions{},
		func(c ReconstructedCommit) error {
			commits = append(commits, c)
			return nil
		})
	if err != nil {
		t.Fatalf("StreamHistory: %v", err)
	}
	if len(res.Dropped) != 1 || !strings.Contains(res.Dropped[0], "v-bad") {
		t.Errorf("Dropped = %v, want one entry naming v-bad", res.Dropped)
	}
	if len(commits) != 1 || commits[0].VersionName != "v-good" {
		t.Errorf("commits = %+v, want only v-good", commits)
	}
}

// staticUsers adapts a fixed user map to StreamHistory's resolver.
func staticUsers(users map[string]site.UserInfo) func([]string) map[string]site.UserInfo {
	return func([]string) map[string]site.UserInfo { return users }
}
