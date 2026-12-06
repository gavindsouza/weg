package pull

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	remote "github.com/gavindsouza/weg/internal/remote/site"
)

// siteBehind is how far the scenario site's clock runs behind this
// machine's in the window scenarios.
const siteBehind = 3 * time.Hour

// newBehindScenario is a scenario whose site clock, sent in every Date
// header, runs siteBehind behind this machine's, with the Server Scripts
// named, each holding "x = 1". It returns the site's time.
func newBehindScenario(t *testing.T, names ...string) (*scenario, time.Time) {
	t.Helper()
	sc := newScenario(t)
	siteNow := time.Now().Add(-siteBehind)
	sc.site.clock = siteNow
	sc.site.users = map[string]string{
		"alice@example.com": "Alice", "bob@example.com": "Bob",
		"carol@example.com": "Carol", "dave@example.com": "Dave",
	}
	for _, name := range names {
		sc.site.docs["Server Script/"+name] = scriptDoc(name, "x = 1")
	}
	return sc, siteNow
}

// version is the Version Frappe records when owner changes name's script
// from from to to at when, in the site's time zone.
func (sc *scenario) version(id, owner, name, from, to string, when time.Time) remote.VersionRecord {
	sc.t.Helper()
	loc, err := time.LoadLocation(sc.site.timeZone)
	if err != nil {
		sc.t.Fatal(err)
	}
	return remote.VersionRecord{
		Name: id, RefDoctype: "Server Script", Docname: name, Owner: owner,
		Creation: when.In(loc).Format("2006-01-02 15:04:05.000000"),
		Data:     `{"changed":[["script",` + quoteJSON(from) + `,` + quoteJSON(to) + `]]}`,
	}
}

// authored returns "<author> <unix seconds>" for every commit from..HEAD
// in order, oldest first: an author and a date name each replayed Version.
func (sc *scenario) authored(from string) []string {
	sc.t.Helper()
	out := sc.git("log", "--reverse", "--no-merges", "--format=%an %at", from+"..HEAD")
	if out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

// replayed names the commit a Version by author at when replays as.
func replayed(author string, when time.Time) string {
	return fmt.Sprintf("%s %d", author, when.Unix())
}

// A site whose clock runs hours behind this machine's: a Version made after
// the clone, by the site's clock, is in the next pull's window. The window
// ends at a time the site gives, so last_sync is never ahead of the site's
// own clock and no later change falls before it.
func TestPullWindowEndsAtSiteTime(t *testing.T) {
	sc, siteNow := newBehindScenario(t, "Calc")
	if err := sc.clone(CloneOptions{}); err != nil {
		t.Fatalf("clone: %v", err)
	}
	cloneHead := sc.git("rev-parse", "HEAD")

	when := siteNow.Add(time.Minute)
	sc.site.docs["Server Script/Calc"] = scriptDoc("Calc", "x = 2")
	sc.site.versions = append(sc.site.versions, sc.version("v-late", "bob@example.com", "Calc", "x = 1", "x = 2", when))
	sc.site.clock = when.Add(time.Minute)
	if _, err := sc.pull(PullOptions{}); err != nil {
		t.Fatalf("pull: %v", err)
	}

	got := sc.authored(cloneHead)
	t.Logf("commits after the clone: %q", got)
	if !slices.Contains(got, replayed("Bob", when)) {
		t.Errorf("Bob's Version at %s (site time) was not replayed; commits: %q", when.Format(time.RFC3339), got)
	}
	config, err := remote.LoadSiteConfig(sc.dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := when.Truncate(time.Microsecond); !config.Sync.LastSync.Equal(want) {
		t.Errorf("last_sync = %s, want the newest Version's creation %s", config.Sync.LastSync, want)
	}
}

// Two Versions share the creation time the first pull's window ends at, and
// a third is made after that window was fixed, while the pull reads the
// entity list. The first pull replays the two; the second replays the third
// and one made between the pulls, and neither pull replays a Version the
// other did. Carol's save lands after the first pull has read Calc, so her
// content reaches the site's documents only after that pull.
func TestPullWindowsOverlapWithoutDuplicates(t *testing.T) {
	sc, siteNow := newBehindScenario(t, "Calc", "Other")
	if err := sc.clone(CloneOptions{}); err != nil {
		t.Fatalf("clone: %v", err)
	}
	cloneHead := sc.git("rev-parse", "HEAD")

	shared := siteNow.Add(time.Minute)
	sc.site.docs["Server Script/Calc"] = scriptDoc("Calc", "x = 2")
	sc.site.docs["Server Script/Other"] = scriptDoc("Other", "x = 2")
	sc.site.versions = append(sc.site.versions,
		sc.version("v-alice", "alice@example.com", "Calc", "x = 1", "x = 2", shared),
		sc.version("v-bob", "bob@example.com", "Other", "x = 1", "x = 2", shared))
	sc.site.clock = shared.Add(time.Minute)

	carolAt := shared.Add(time.Minute)
	injected := false
	sc.site.beforePage = func(doctype string, _ int) {
		if doctype != "Server Script" || injected {
			return
		}
		injected = true
		sc.site.versions = append(sc.site.versions,
			sc.version("v-carol", "carol@example.com", "Calc", "x = 2", "x = 3", carolAt))
	}
	if _, err := sc.pull(PullOptions{}); err != nil {
		t.Fatalf("first pull: %v", err)
	}
	if !injected {
		t.Fatal("the first pull read no Server Script list")
	}
	firstHead := sc.git("rev-parse", "HEAD")

	sc.site.docs["Server Script/Calc"] = scriptDoc("Calc", "x = 3")
	daveAt := carolAt.Add(time.Minute)
	sc.site.docs["Server Script/Other"] = scriptDoc("Other", "x = 3")
	sc.site.versions = append(sc.site.versions,
		sc.version("v-dave", "dave@example.com", "Other", "x = 2", "x = 3", daveAt))
	sc.site.clock = daveAt.Add(time.Minute)
	if _, err := sc.pull(PullOptions{}); err != nil {
		t.Fatalf("second pull: %v", err)
	}

	first, second := sc.authored(cloneHead), sc.authored(firstHead)
	first = first[:len(first)-len(second)]
	t.Logf("first pull: %q", first)
	t.Logf("second pull: %q", second)
	want := map[string][]string{
		"first pull":  {replayed("Alice", shared), replayed("Bob", shared)},
		"second pull": {replayed("Carol", carolAt), replayed("Dave", daveAt)},
	}
	got := map[string][]string{"first pull": first, "second pull": second}
	count := map[string]int{}
	for _, pull := range slices.Sorted(maps.Keys(want)) {
		for _, c := range got[pull] {
			count[c]++
		}
		for _, v := range want[pull] {
			if !slices.Contains(got[pull], v) {
				t.Errorf("%s did not replay %s; it made %q", pull, v, got[pull])
			}
		}
	}
	for _, pull := range want {
		for _, v := range pull {
			if count[v] > 1 {
				t.Errorf("%s was replayed %d times", v, count[v])
			}
		}
	}
	if s := sc.read(calcPath); !strings.Contains(s, `"x = 3"`) {
		t.Errorf("Calc after both pulls:\n%s", s)
	}
}
