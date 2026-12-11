package pull

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/history"
	remote "github.com/gavindsouza/weg/internal/remote/site"
)

// manyScripts is how many Server Scripts the paging scenarios hold: two and
// a half pages of a list.
const manyScripts = 250

// scriptName is the name of the i-th Server Script. Names are lowercase:
// Frappe compares them case-insensitively, the fake site byte by byte.
func scriptName(i int) string { return fmt.Sprintf("s%03d", i) }

// newManyScripts is a scenario whose site holds manyScripts Server Scripts,
// each modified a second after the one before it, so the site's default
// list order (modified desc) puts s249 first.
func newManyScripts(t *testing.T) *scenario {
	t.Helper()
	sc := newScenario(t)
	sc.site.users = map[string]string{"bob@example.com": "Bob"}
	start := time.Date(2025, 3, 1, 8, 0, 0, 0, time.UTC)
	for i := range manyScripts {
		doc := scriptDoc(scriptName(i), "x = 1")
		doc["modified"] = start.Add(time.Duration(i) * time.Second).Format("2006-01-02 15:04:05.000000")
		sc.site.docs["Server Script/"+scriptName(i)] = doc
	}
	return sc
}

// bumpAfterFirstPage has someone save name, on the third page of the
// Server Script list by the site's default order (modified desc), at
// modified, once the list's first page has been served: it moves to the
// top of that order. Offset paging then serves a record of the first page
// again and never serves name.
func (sc *scenario) bumpAfterFirstPage(name, modified string) {
	pages := 0
	sc.site.beforePage = func(doctype string, _ int) {
		if doctype != "Server Script" {
			return
		}
		if pages++; pages == 2 {
			sc.site.docs["Server Script/"+name]["modified"] = modified
		}
	}
}

// A record saved between two pages of a list is listed once and nothing
// is skipped: the fetch lists 250 distinct Server Scripts and the clone
// writes 250 files.
func TestPagingSurvivesARecordChangingBetweenPages(t *testing.T) {
	sc := newManyScripts(t)

	sc.bumpAfterFirstPage("s010", "2026-01-01 00:00:00.000000")
	cfg := remote.NewSiteConfig(sc.site.srv.URL, "test")
	excludeEntities(&cfg.Sync.Entities, cloneExcludes)
	result, err := history.NewFetcher(remote.NewClient(sc.site.srv.URL, "k", "s"), cfg).FetchAll(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, e := range result.Entities {
		seen[e.Name]++
	}
	var twice, missing []string
	for i := range manyScripts {
		switch seen[scriptName(i)] {
		case 1:
		case 0:
			missing = append(missing, scriptName(i))
		default:
			twice = append(twice, scriptName(i))
		}
	}
	t.Logf("fetched %d entities, %d distinct", len(result.Entities), len(seen))
	if len(twice) > 0 || len(missing) > 0 {
		t.Errorf("the fetch listed %v more than once and never listed %v", twice, missing)
	}

	// s010 now heads the list; s020 is on its third page.
	sc.bumpAfterFirstPage("s020", "2026-01-02 00:00:00.000000")
	if cloneErr := sc.clone(CloneOptions{NoHistory: true}); cloneErr != nil {
		t.Fatalf("clone: %v", cloneErr)
	}
	files, err := os.ReadDir(filepath.Join(sc.dir, "projects", "server_script"))
	if err != nil {
		t.Fatal(err)
	}
	// Each document is its JSON and the sibling file of its script.
	docs := 0
	for _, f := range files {
		if strings.HasSuffix(f.Name(), ".json") {
			docs++
		}
	}
	t.Logf("the clone wrote %d Server Script documents", docs)
	if docs != manyScripts {
		t.Errorf("the clone wrote %d Server Script documents, want %d", docs, manyScripts)
	}
}

// Bob edits every script, one Version each, a second apart. Once the
// first page of Versions is served, the site prunes its oldest Version, as
// its log clearing does. No Version is skipped: every one the site still
// has is replayed, and so is the pruned one, which the first page served
// before it went. That is one commit by Bob per script.
func TestPagingVersionsWithAPrunedRow(t *testing.T) {
	sc := newManyScripts(t)
	edited := time.Now().Add(-time.Hour)
	for i := range manyScripts {
		name := scriptName(i)
		sc.site.docs["Server Script/"+name]["script"] = "x = 2"
		sc.site.versions = append(sc.site.versions,
			sc.version("v"+name[1:], "bob@example.com", name, "x = 1", "x = 2", edited.Add(time.Duration(i)*time.Second)))
	}
	pages := 0
	sc.site.beforeVersions = func(q url.Values) {
		if q.Get("limit_page_length") == "1" {
			return // the window's end
		}
		if pages++; pages == 2 {
			sc.site.versions = slices.DeleteFunc(sc.site.versions, func(v remote.VersionRecord) bool {
				return v.Name == "v000"
			})
		}
	}
	if err := sc.clone(CloneOptions{}); err != nil {
		t.Fatalf("clone: %v", err)
	}

	// byBob counts Bob's commits by the document they change: a commit
	// that changes a script's JSON and its sibling file counts once.
	byBob := map[string]int{}
	author, seen := "", map[string]bool{}
	for line := range strings.SplitSeq(sc.git("log", "--no-merges", "--name-only", "--format=@%an"), "\n") {
		if doc, ok := export.EntityOfSibling(line); ok {
			line = doc
		}
		switch {
		case strings.HasPrefix(line, "@"):
			author, seen = line[1:], map[string]bool{}
		case author == "Bob" && line != "" && !seen[line]:
			seen[line] = true
			byBob[line]++
		}
	}
	t.Logf("replayed %d Versions: the %d the site still has and v000, served before it was pruned",
		len(byBob), len(sc.site.versions))
	for i := range manyScripts {
		path := "projects/server_script/" + scriptName(i) + ".json"
		if byBob[path] != 1 {
			t.Errorf("%s has %d commits by Bob, want 1", path, byBob[path])
		}
	}
	if len(byBob) != len(sc.site.versions)+1 {
		t.Errorf("replayed %d Versions, want the %d the site still has and the pruned one",
			len(byBob), len(sc.site.versions))
	}
}
