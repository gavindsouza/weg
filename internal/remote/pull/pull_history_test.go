/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package pull

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/history"
	remote "github.com/gavindsouza/weg/internal/remote/site"
)

// fakeHistorySite serves what the history pipeline reads from Frappe: the
// System Settings time zone, Version rows (honouring the list filters,
// ordering and paging weg sends), users and the trash (Deleted Document).
type fakeHistorySite struct {
	t           *testing.T
	timeZone    string
	versions    []remote.VersionRecord
	users       map[string]string // email -> full name
	failVersion bool
	// deleted are the site's Deleted Document rows: name, deleted_doctype,
	// deleted_name, owner, creation and (optionally) data.
	deleted []map[string]string
	// deletedStatus, when set, is the status Deleted Document reads answer
	// with (403: the API user may not read the trash).
	deletedStatus int
	// timeZoneStatus, when set, is the status the System Settings read
	// answers with (403: the API user may not read System Settings).
	timeZoneStatus int
	// userTimeZone is what frappe.client.get_time_zone answers: the API
	// user's own "time_zone" default, which shadows the site's.
	userTimeZone string
	// docs are the documents the site has, keyed "<doctype>/<name>"; any
	// other document read answers 404, as for a deleted one.
	docs map[string]map[string]any
	// docStatus, keyed like docs, is the status a document read answers
	// with instead (403: the API user may not read it; 5xx: a failure).
	docStatus map[string]int
	// listed are the doctypes a list request (GET /api/resource/<doctype>)
	// answers 200 for, with the names of the docs of that doctype; a list
	// request for any other doctype is unexpected.
	listed map[string]bool
	// listStatus, by doctype, is the status the one-row list probe
	// (fields ["name"], limit_page_length 1) answers with: 403 when the
	// API user may not list it, 404 when the site has no such DocType.
	// Unset, the probe answers 200 with one row.
	listStatus   map[string]int
	versionCalls atomic.Int32 // Version requests come in parallel
	// metaStatus, by doctype, is the status a field meta read
	// (frappe.desk.form.load.getdoctype) answers with instead of siteMeta.
	metaStatus map[string]int
	metaCalls  atomic.Int32
	// meta, when set, is field meta the site serves besides siteMeta's, in
	// its form.
	meta map[string][]string
	// beforeVersions, when set, is called with each Version list request's
	// query before it is answered, so a test can change the rows between
	// pages.
	beforeVersions func(q url.Values)
	server         *httptest.Server
}

func newFakeHistorySite(t *testing.T) *fakeHistorySite {
	t.Helper()
	s := &fakeHistorySite{t: t, timeZone: "Europe/Berlin", users: map[string]string{}}
	s.server = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.server.Close)
	return s
}

func (s *fakeHistorySite) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	q := r.URL.Query()

	switch r.URL.Path {
	case "/api/method/frappe.client.get_single_value":
		if s.failWith(w, s.timeZoneStatus) {
			return
		}
		s.reply(w, map[string]any{"message": s.timeZone})

	case "/api/method/frappe.client.get_time_zone":
		s.reply(w, map[string]any{"message": map[string]any{"time_zone": s.userTimeZone}})

	case "/api/resource/Version":
		s.serveVersions(w, q)

	case "/api/method/frappe.desk.form.load.getdoctype":
		s.serveMeta(w, q.Get("doctype"))

	case "/api/resource/User":
		var data []map[string]any
		for email, name := range s.users {
			data = append(data, map[string]any{"name": email, "email": email, "full_name": name})
		}
		s.reply(w, map[string]any{"data": data})

	case "/api/resource/Deleted Document":
		if s.failWith(w, s.deletedStatus) {
			return
		}
		s.reply(w, map[string]any{"data": s.deletedRows(q)})

	case "/api/resource/DocType":
		if !s.listed["DocType"] && r.Method == http.MethodGet && !isListProbe(q) {
			s.reply(w, map[string]any{"data": s.listedDocTypes(q)})
			return
		}
		s.serveDocument(w, r)

	default:
		s.serveDocument(w, r)
	}
}

func (s *fakeHistorySite) reply(w http.ResponseWriter, v any) {
	if err := json.NewEncoder(w).Encode(v); err != nil {
		s.t.Errorf("fake site reply: %v", err)
	}
}

// failWith answers a permission error with status when one is set.
func (s *fakeHistorySite) failWith(w http.ResponseWriter, status int) bool {
	if status == 0 {
		return false
	}
	w.WriteHeader(status)
	s.reply(w, map[string]any{"exc_type": "PermissionError"})
	return true
}

func (s *fakeHistorySite) serveVersions(w http.ResponseWriter, q url.Values) {
	s.versionCalls.Add(1)
	if s.beforeVersions != nil {
		s.beforeVersions(q)
	}
	if s.failVersion {
		w.WriteHeader(http.StatusInternalServerError)
		s.reply(w, map[string]any{"exc": "boom"})
		return
	}
	var list [][]any
	if err := json.Unmarshal([]byte(q.Get("filters")), &list); err != nil {
		s.t.Errorf("Version filters are not a filter list: %v", err)
	}
	filters := requestFilters(s.t, q)
	byName := map[string]remote.VersionRecord{}
	var rows []map[string]any
	for _, v := range s.versions {
		row := map[string]any{
			"name": v.Name, "ref_doctype": v.RefDoctype, "docname": v.Docname, "creation": v.Creation,
		}
		if filters.match(row) {
			byName[v.Name] = v
			rows = append(rows, row)
		}
	}
	page := pageRows(rows, q)
	data := make([]remote.VersionRecord, 0, len(page))
	for _, row := range page {
		data = append(data, byName[mustString(row["name"])])
	}
	s.reply(w, map[string]any{"data": data})
}

// requestFilters parses a list request's filters; a malformed one fails
// the test.
func requestFilters(t *testing.T, q url.Values) siteFilters {
	t.Helper()
	filters, err := parseSiteFilters(q.Get("filters"))
	if err != nil {
		t.Errorf("filters: %v", err)
	}
	return filters
}

// pageRows orders rows as order_by asks (creation, then name, when it does
// not say) and returns the page limit_start and limit_page_length select.
func pageRows(rows []map[string]any, q url.Values) []map[string]any {
	orderBy := q.Get("order_by")
	if orderBy == "" {
		orderBy = "creation asc"
	}
	sortSiteRows(rows, orderBy)
	start, _ := strconv.Atoi(q.Get("limit_start"))
	start = min(max(start, 0), len(rows))
	end := len(rows)
	if size, err := strconv.Atoi(q.Get("limit_page_length")); err == nil && size > 0 {
		end = min(start+size, len(rows))
	}
	return rows[start:end]
}

func (s *fakeHistorySite) serveDocument(w http.ResponseWriter, r *http.Request) {
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/resource/")
	doctype, name, isDoc := strings.Cut(rest, "/")
	if ok && !isDoc && r.Method == http.MethodGet && isListProbe(r.URL.Query()) {
		s.serveListProbe(w, doctype)
		return
	}
	if ok && !isDoc && r.Method == http.MethodGet && s.listed[doctype] {
		s.reply(w, map[string]any{"data": s.names(doctype)})
		return
	}
	if ok && isDoc && r.Method == http.MethodGet {
		if s.failWith(w, s.docStatus[doctype+"/"+name]) {
			return
		}
		if doc, found := s.docs[doctype+"/"+name]; found {
			s.reply(w, map[string]any{"data": doc})
			return
		}
		w.WriteHeader(http.StatusNotFound)
		s.reply(w, map[string]any{"exc_type": "DoesNotExistError"})
		return
	}
	s.t.Errorf("unexpected request %s %s", r.Method, r.URL)
	w.WriteHeader(http.StatusNotFound)
}

// listedDocTypes answers the DocType list a fetch asks which of some
// doctypes the site has ([["name", "in", [...]]]) with the DocType
// documents the site holds of them.
func (s *fakeHistorySite) listedDocTypes(q url.Values) []map[string]any {
	var filters [][]any
	if err := json.Unmarshal([]byte(q.Get("filters")), &filters); err != nil || len(filters) != 1 ||
		len(filters[0]) != 3 || filters[0][0] != "name" || filters[0][1] != "in" {
		s.t.Errorf("unexpected DocType list filters %s", q.Get("filters"))
		return nil
	}
	names, _ := filters[0][2].([]any)
	rows := []map[string]any{}
	for _, n := range names {
		if name, _ := n.(string); s.docs["DocType/"+name] != nil {
			rows = append(rows, map[string]any{"name": name})
		}
	}
	return rows
}

// isListProbe reports whether a list request is the probe a pull makes
// to learn whether the API user can list a DocType: one row, its name.
func isListProbe(q url.Values) bool {
	return q.Get("fields") == `["name"]` && q.Get("limit_page_length") == "1"
}

// serveListProbe answers the list probe for doctype with its listStatus:
// 403 as a PermissionError, 404 as a DoesNotExistError, unset as 200 with
// one row.
func (s *fakeHistorySite) serveListProbe(w http.ResponseWriter, doctype string) {
	switch status := s.listStatus[doctype]; status {
	case 0, http.StatusOK:
		s.reply(w, map[string]any{"data": []map[string]any{{"name": "any"}}})
	case http.StatusNotFound:
		w.WriteHeader(status)
		s.reply(w, map[string]any{"exc_type": "DoesNotExistError"})
	default:
		s.failWith(w, status)
	}
}

// names lists the names of the site's documents of doctype, sorted, as a
// list request returns them.
func (s *fakeHistorySite) names(doctype string) []map[string]any {
	var names []string
	for key := range s.docs {
		if dt, name, _ := strings.Cut(key, "/"); dt == doctype {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	rows := make([]map[string]any, 0, len(names))
	for _, name := range names {
		rows = append(rows, map[string]any{"name": name})
	}
	return rows
}

// deletedRows answers a Deleted Document list request: its filter list
// (deleted_doctype, creation bounds, or a name cursor), order and page.
func (s *fakeHistorySite) deletedRows(q url.Values) []map[string]string {
	filters := requestFilters(s.t, q)
	byName := map[string]map[string]string{}
	var rows []map[string]any
	for _, d := range s.deleted {
		row := map[string]any{}
		for k, v := range d {
			row[k] = v
		}
		if filters.match(row) {
			byName[d["name"]] = d
			rows = append(rows, row)
		}
	}
	var out []map[string]string
	for _, row := range pageRows(rows, q) {
		out = append(out, byName[mustString(row["name"])])
	}
	return out
}

// mustString reads a fixture value; one with the wrong shape is a bug in
// the test, so it panics.
func mustString(v any) string {
	s, ok := v.(string)
	if !ok {
		panic(fmt.Sprintf("filter value %v is not a string", v))
	}
	return s
}

// historyRepo is a weg remote clone directory with one committed export.
type historyRepo struct {
	t      *testing.T
	root   string // repository root
	dir    string // the export: root, or a subdirectory of it (weg -C)
	site   *fakeHistorySite
	config *remote.SiteConfig
	eng    *engine // records what the setup and every pull report
}

func newHistoryRepo(t *testing.T, site *fakeHistorySite, lastSync time.Time, base []remote.Entity) *historyRepo {
	t.Helper()
	return newHistoryRepoIn(t, site, lastSync, base, "")
}

// newHistoryRepoIn is newHistoryRepo with the export in the subdirectory sub
// of the repository, the layout `weg -C sub` works on.
func newHistoryRepoIn(t *testing.T, site *fakeHistorySite, lastSync time.Time, base []remote.Entity,
	sub string,
) *historyRepo {
	t.Helper()
	// Every scenario's tip is pinned, so
	// git reads no config but the repository's and stamps every commit
	// not dated by the replay with the same date, and site.toml holds
	// nothing that changes from run to run. Requests still go to
	// site.server.URL.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_DATE", fixedGitDate)
	t.Setenv("GIT_COMMITTER_DATE", fixedGitDate)
	root := t.TempDir()
	dir := filepath.Join(root, sub)
	mkdirAll(t, dir)
	gitRun(t, root, "init", "-q", "-b", "main")
	gitRun(t, root, "config", "user.name", "weg-sync[bot]")
	gitRun(t, root, "config", "user.email", "bot@example.com")
	gitRun(t, root, "config", "commit.gpgsign", "false")
	cfg := remote.NewSiteConfig(fixedSiteURL, "test")
	cfg.Site.ClonedAt = fixedClonedAt
	cfg.Sync.LastSync = lastSync
	if err := cfg.Save(dir); err != nil {
		t.Fatal(err)
	}
	if err := export.WriteStateIgnore(dir); err != nil {
		t.Fatal(err)
	}
	eng := newTestEngine(t)
	writeEntities(t, dir, base)
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", "chore(sync): scheduled export")
	return &historyRepo{t: t, root: root, dir: dir, site: site, config: cfg, eng: eng}
}

// pull runs the history pipeline the way `weg remote pull` does.
func (r *historyRepo) pull(until time.Time, current []remote.Entity) error {
	r.t.Helper()
	return r.pullResult(until, &remote.FetchResult{Entities: current})
}

// pullContext runs the history pipeline once, under ctx, with the
// repository's own writer only, onto the export's site branch. The config's
// last_sync then follows site.toml, where only a pull that lands moves it.
func (r *historyRepo) pullContext(ctx context.Context, until time.Time, result *remote.FetchResult) error {
	r.t.Helper()
	client := remote.NewClient(r.site.server.URL, "key", "secret")
	cfg := r.config
	site, err := r.eng.openSiteRef(ctx, r.dir, cfg)
	if err != nil {
		return err
	}
	fetcher := history.NewFetcher(client, cfg)
	loc, _, err := r.eng.siteLocation(ctx, fetcher, cfg.Sync.LastSync)
	if err != nil {
		return err
	}
	err = r.eng.reconstructHistory(ctx, historyRun{
		dir:           r.dir,
		siteURL:       cfg.Site.URL,
		config:        cfg,
		site:          site,
		fetcher:       fetcher,
		result:        result,
		location:      loc,
		since:         cfg.Sync.LastSync,
		until:         until,
		fromCommitted: true,
	})
	if saved, loadErr := remote.LoadSiteConfig(r.dir); loadErr == nil {
		cfg.Sync.LastSync = saved.Sync.LastSync
	}
	return err
}

// snapshotPull runs a snapshot pull (--no-history) of result at until in
// the export, as the command does from inside it.
func (r *historyRepo) snapshotPull(until time.Time, result *remote.FetchResult) error {
	r.t.Helper()
	r.t.Chdir(r.dir)
	eng := newTestEngine(r.t)
	site, err := eng.openSiteRef(r.t.Context(), ".", r.config)
	if err != nil {
		return err
	}
	fetcher := history.NewFetcher(remote.NewClient(r.site.server.URL, "key", "secret"), r.config)
	return eng.pullSnapshot(r.t.Context(), ".", r.config, site,
		&fetched{fetcher: fetcher, result: result, syncedAt: until}, "")
}

// writeEntities writes entities and their modules.txt into the export at
// dir, as a pull leaves them.
func writeEntities(t *testing.T, dir string, entities []remote.Entity) {
	t.Helper()
	mods := make(map[string]bool)
	for _, ent := range entities {
		if err := export.WriteEntity(dir, ent); err != nil {
			t.Fatal(err)
		}
		mods[ent.Module] = true
	}
	if len(entities) > 0 {
		if err := export.WriteModules(filepath.Join(dir, export.ModulesFile), mods); err != nil {
			t.Fatal(err)
		}
	}
}

// loggedCommit is a commit as a scenario reads it. files are the files it
// changes, a sibling file counted as its document's JSON: they name the
// documents a commit changes. sibling_test.go checks the sibling files.
type loggedCommit struct {
	sha, author, authorDate, committerDate, subject string
	files                                           []string
}

func (r *historyRepo) log(since string) []loggedCommit {
	r.t.Helper()
	var out []loggedCommit
	for _, sha := range strings.Fields(gitRun(r.t, r.dir, "rev-list", "--reverse", since+"..HEAD")) {
		meta := strings.Split(gitRun(r.t, r.dir, "log", "-1", "--format=%an%x00%aI%x00%cI%x00%s", sha), "\x00")
		files := strings.Fields(gitRun(r.t, r.dir, "diff-tree", "-r", "--relative", "--no-commit-id", "--name-only", sha+"^",
			sha))
		out = append(out, loggedCommit{sha, meta[0], meta[1], meta[2], meta[3], documentsOf(files)})
	}
	return out
}

// documentsOf returns files, sorted, with each sibling file replaced by its
// document's JSON path, once.
func documentsOf(files []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range files {
		if doc, ok := export.EntityOfSibling(f); ok {
			f = doc
		}
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}

func (r *historyRepo) show(rev, path string) string {
	r.t.Helper()
	return gitRun(r.t, r.dir, "show", rev+":./"+path)
}

func marshalExport(t *testing.T, data map[string]any) string {
	t.Helper()
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func copyDoc(m map[string]any, kv ...any) map[string]any {
	b, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		panic(err)
	}
	for i := 0; i+1 < len(kv); i += 2 {
		out[mustString(kv[i])] = kv[i+1]
	}
	return out
}

// End to end against a fake site in Europe/Berlin: a pull replays whole
// documents with their authors and true offsets, puts Custom Field and
// Property Setter changes into their DocType files, credits a new document
// to its creator, skips what the previous pull covered, leaves the reconcile
// commit with nothing but last_sync, and a second pull replays nothing again.
func TestReconstructHistoryPull(t *testing.T) {
	fx := newReconstructFixture(t)
	repo, until := fx.repo, fx.until

	if err := repo.pull(until, fx.current); err != nil {
		t.Fatalf("pull: %v", err)
	}

	got := repo.log(fx.baseSHA)
	checkReconstructLog(t, got, fx)
	checkReconstructDocuments(t, got, fx)
	if out := gitRun(t, repo.dir, "status", "--porcelain"); out != "" {
		t.Errorf("working tree not clean after pull:\n%s", out)
	}

	// Second pull, nothing new on the site except v06 (now inside the window).
	afterFirst := gitRun(t, repo.dir, "rev-parse", "HEAD")
	scriptLater := copyDoc(fx.scriptNow, "disabled", 1)
	fx.current[0].Data = scriptLater
	if err := repo.pull(until.Add(24*time.Hour), fx.current); err != nil {
		t.Fatalf("second pull: %v", err)
	}
	second := repo.log(afterFirst)
	if len(second) != 2 || second[0].author != "Bob" || second[0].authorDate != "2026-10-21T07:17:30+02:00" ||
		second[1].author != "Weg" || strings.Join(second[1].files, ",") != ".weg/site.toml" {
		for _, c := range second {
			t.Logf("%s %s %s %v", c.author, c.authorDate, c.subject, c.files)
		}
		t.Fatalf("second pull should replay only v06, then record last_sync")
	}
}

// reconstructFixture is the committed export, the site's current documents
// and the version rows TestReconstructHistoryPull replays.
type reconstructFixture struct {
	repo                                *historyRepo
	until                               time.Time
	baseSHA                             string
	current                             []remote.Entity
	script, scriptNow, cfNow, psNow, cs map[string]any
	scriptPath, cfPath, psPath, csPath  string
}

func newReconstructFixture(t *testing.T) *reconstructFixture {
	t.Helper()
	site := newFakeHistorySite(t)
	site.users = map[string]string{"alice@example.com": "Alice", "bob@example.com": "Bob", "carol@example.com": "Carol"}
	lastSync := time.Date(2026, 10, 20, 5, 30, 35, 288949976, time.UTC) // 07:30:35 Berlin
	fx := &reconstructFixture{
		until:      time.Date(2026, 10, 21, 5, 17, 30, 0, time.UTC),
		scriptPath: "projects/server_script/calc.json",
		cfPath:     "accounts/custom_field/subscription.json",
		psPath:     "projects/property_setter/project.json",
		csPath:     "projects/client_script/greeter.json",
	}

	fx.script = map[string]any{
		"doctype": "Server Script", "name": "Calc", "module": "Projects",
		"script_type": "API", "api_method": "calc", "disabled": 0, "script": "x = 1\ny = 2\n",
		"modified": "2026-10-01 10:00:00.000000", "owner": "admin@example.com", "creation": "2026-01-01 09:00:00.000000",
	}
	rowX := map[string]any{"name": "Subscription-x", "dt": "Subscription", "fieldname": "x", "hidden": 0}
	rowY := map[string]any{"name": "Subscription-y", "dt": "Subscription", "fieldname": "y", "hidden": 0}
	ps := map[string]any{
		"name": "Project-status-hidden", "doc_type": "Project", "field_name": "status",
		"property": "hidden", "value": "0",
	}
	fx.cs = map[string]any{
		"doctype": "Client Script", "name": "Greeter", "dt": "Project", "enabled": 1,
		"script": "hello()", "owner": "carol@example.com", "creation": "2026-10-20 13:00:00.000000",
	}

	ent := func(et remote.EntityType, name, module, path string, data map[string]any) remote.Entity {
		return remote.Entity{Type: et, Name: name, Module: module, Data: data, FilePath: path}
	}
	cfDoc := map[string]any{"doctype": "Subscription", "custom_fields": []any{rowX, rowY}}
	psDoc := map[string]any{"doctype": "Project", "property_setters": []any{ps}}
	base := []remote.Entity{
		ent(remote.EntityServerScript, "Calc", "Projects", fx.scriptPath, fx.script),
		ent(remote.EntityCustomField, "Subscription", "Accounts", fx.cfPath, cfDoc),
		ent(remote.EntityPropertySetter, "Project", "Projects", fx.psPath, psDoc),
	}
	fx.repo = newHistoryRepo(t, site, lastSync, base)
	fx.baseSHA = gitRun(t, fx.repo.dir, "rev-parse", "HEAD")

	fx.scriptNow = copyDoc(fx.script, "script", "x = 3\ny = 2\n", "modified", "2026-10-20 12:00:00.500000")
	// Rows in the shape the fetcher builds them, with the site's bumped modified.
	fx.cfNow = map[string]any{"doctype": "Subscription", "custom_fields": []map[string]any{
		copyDoc(rowX, "hidden", 1, "modified", "2026-10-20 10:00:00.100000"), rowY,
	}}
	fx.psNow = map[string]any{"doctype": "Project", "property_setters": []map[string]any{
		copyDoc(ps, "value", "1", "modified", "2026-10-20 11:00:00.100000"),
	}}
	fx.current = []remote.Entity{
		ent(remote.EntityServerScript, "Calc", "Projects", fx.scriptPath, fx.scriptNow),
		ent(remote.EntityCustomField, "Subscription", "Accounts", fx.cfPath, fx.cfNow),
		ent(remote.EntityPropertySetter, "Project", "Projects", fx.psPath, fx.psNow),
		ent(remote.EntityClientScript, "Greeter", "Projects", fx.csPath, fx.cs),
	}
	site.versions = reconstructVersions()
	return fx
}

func reconstructVersions() []remote.VersionRecord {
	v := func(name, doctype, docname, owner, creation, data string) remote.VersionRecord {
		return remote.VersionRecord{
			Name: name, RefDoctype: doctype, Docname: docname, Owner: owner,
			Creation: creation, Data: data,
		}
	}
	return []remote.VersionRecord{
		// Covered by the previous pull (07:30:35.288 Berlin): never replayed.
		v("v00", "Server Script", "Calc", "bob@example.com", "2026-10-20 07:30:35.100000",
			`{"changed":[["script","x = 0\ny = 2\n","x = 1\ny = 2\n"]]}`),
		v("v01", "Server Script", "Calc", "alice@example.com", "2026-10-20 09:00:00.000000",
			`{"changed":[["script","x = 1\ny = 2\n","x = 2\ny = 2\n"]]}`),
		v("v02", "Custom Field", "Subscription-x", "carol@example.com", "2026-10-20 10:00:00.000000",
			`{"changed":[["hidden",0,1]]}`),
		v("v03", "Custom Field", "Sales Invoice-system_field", "admin@example.com", "2026-10-20 10:30:00.000000",
			`{"changed":[["insert_after","a","b"]]}`),
		v("v04", "Property Setter", "Project-status-hidden", "alice@example.com", "2026-10-20 11:00:00.000000",
			`{"changed":[["value","0","1"]]}`),
		v("v05", "Server Script", "Calc", "bob@example.com", "2026-10-20 12:00:00.000000",
			`{"changed":[["script","x = 2\ny = 2\n","x = 3\ny = 2\n"]]}`),
		// After this pull's sync time: left for the next pull.
		v("v06", "Server Script", "Calc", "bob@example.com", "2026-10-21 07:17:30.000001",
			`{"changed":[["disabled",0,1]]}`),
	}
}

// checkReconstructLog asserts authors, dates, subjects and files of the
// replayed commits and the closing reconcile commit.
func checkReconstructLog(t *testing.T, got []loggedCommit, fx *reconstructFixture) {
	t.Helper()
	want := []struct {
		author, date, subjectPrefix string
		files                       []string
	}{
		{"Alice", "2026-10-20T09:00:00+02:00", "", []string{fx.scriptPath}},
		{"Carol", "2026-10-20T10:00:00+02:00", "chore(Subscription)", []string{fx.cfPath}},
		{"Alice", "2026-10-20T11:00:00+02:00", "chore(Project)", []string{fx.psPath}},
		{"Bob", "2026-10-20T12:00:00+02:00", "", []string{fx.scriptPath}},
		{"Carol", "2026-10-20T13:00:00+02:00", "feat(", []string{fx.csPath}},
		{"Weg", "", "chore(sync): reconcile", []string{".weg/site.toml"}},
	}
	if len(got) != len(want) {
		for _, c := range got {
			t.Logf("%s %s %s %v", c.author, c.authorDate, c.subject, c.files)
		}
		t.Fatalf("got %d commits, want %d", len(got), len(want))
	}
	for i, w := range want {
		c := got[i]
		if c.author != w.author || (w.date != "" && (c.authorDate != w.date || c.committerDate != w.date)) ||
			!strings.HasPrefix(c.subject, w.subjectPrefix) || strings.Join(c.files, ",") != strings.Join(w.files, ",") {
			t.Errorf("commit %d = %+v, want %+v", i, c, w)
		}
		for _, f := range c.files {
			if strings.HasPrefix(f, "_/") {
				t.Errorf("commit %d touches phantom file %s", i, f)
			}
		}
	}
}

// checkReconstructDocuments asserts each replayed commit holds whole documents.
func checkReconstructDocuments(t *testing.T, got []loggedCommit, fx *reconstructFixture) {
	t.Helper()
	repo := fx.repo
	first := copyDoc(fx.script, "script", "x = 2\ny = 2\n")
	if s := repo.showDoc(got[0].sha, fx.scriptPath); s != exportedJSON(t, fx.scriptPath, first) {
		t.Errorf("first script commit is not the whole document:\n%s", s)
	}
	if s := repo.showDoc(got[3].sha, fx.scriptPath); s != exportedJSON(t, fx.scriptPath, fx.scriptNow) {
		t.Errorf("last script commit is not the current document:\n%s", s)
	}
	if s := repo.showDoc(got[1].sha, fx.cfPath); s != exportedJSON(t, fx.cfPath, fx.cfNow) {
		t.Errorf("custom field commit:\n%s", s)
	}
	if s := repo.showDoc(got[2].sha, fx.psPath); s != exportedJSON(t, fx.psPath, fx.psNow) {
		t.Errorf("property setter commit:\n%s", s)
	}
	if s := repo.showDoc(got[4].sha, fx.csPath); s != exportedJSON(t, fx.csPath, fx.cs) {
		t.Errorf("creation commit:\n%s", s)
	}
}

// A failed Version fetch still leaves a usable snapshot commit, but the run
// returns an error (non-zero exit) so automation sees the missing history.
func TestReconstructHistoryPullFetchFailure(t *testing.T) {
	site := newFakeHistorySite(t)
	site.failVersion = true
	script := map[string]any{"doctype": "Server Script", "name": "Calc", "script": "x = 1"}
	path := "projects/server_script/calc.json"
	repo := newHistoryRepo(t, site, time.Date(2026, 10, 20, 5, 0, 0, 0, time.UTC),
		[]remote.Entity{{Type: remote.EntityServerScript, Name: "Calc", Module: "Projects", Data: script, FilePath: path}})
	baseSHA := gitRun(t, repo.dir, "rev-parse", "HEAD")

	now := []remote.Entity{{
		Type: remote.EntityServerScript, Name: "Calc", Module: "Projects",
		Data: copyDoc(script, "script", "x = 2"), FilePath: path,
	}}
	err := repo.pull(time.Date(2026, 10, 21, 5, 0, 0, 0, time.UTC), now)
	if err == nil || errs.ExitCode(err) == 0 {
		t.Fatalf("pull error = %v, want a non-zero exit", err)
	}
	log := repo.log(baseSHA)
	if len(log) != 1 || !strings.HasPrefix(log[0].subject, "chore(sync): snapshot pull") {
		t.Fatalf("want one snapshot commit, got %+v", log)
	}
	if s := repo.showDoc("HEAD", path); s != exportedJSON(t, path, now[0].Data) {
		t.Errorf("snapshot does not hold the current state:\n%s", s)
	}
}

// When System Settings cannot be read, a pull stops before fetching any
// Version: guessing a zone would place the window hours off (replaying what
// the last pull covered, or skipping changes). frappe.client.get_time_zone is
// readable but answers with the API user's own zone (here Asia/Kolkata while
// the site runs Europe/Berlin), so it must not stand in for the site's.
// Nothing is committed, the working tree is untouched and last_sync stays, so
// the next run covers the window.
func TestReconstructHistoryPullUnknownTimeZone(t *testing.T) {
	site := newFakeHistorySite(t)
	site.timeZoneStatus = http.StatusForbidden
	site.userTimeZone = "Asia/Kolkata"
	script := map[string]any{"doctype": "Server Script", "name": "Calc", "script": "x = 1"}
	path := "projects/server_script/calc.json"
	repo := newHistoryRepo(t, site, time.Date(2026, 10, 20, 5, 0, 0, 0, time.UTC),
		[]remote.Entity{{Type: remote.EntityServerScript, Name: "Calc", Module: "Projects", Data: script, FilePath: path}})
	baseSHA := gitRun(t, repo.dir, "rev-parse", "HEAD")
	siteToml, _ := os.ReadFile(filepath.Join(repo.dir, ".weg", "site.toml"))
	site.versions = []remote.VersionRecord{{
		Name: "v1", RefDoctype: "Server Script", Docname: "Calc",
		Owner: "a@example.com", Creation: "2026-10-20 06:30:00.000000", Data: `{"changed":[["script","x = 1","x = 2"]]}`,
	}}

	now := []remote.Entity{{
		Type: remote.EntityServerScript, Name: "Calc", Module: "Projects",
		Data: copyDoc(script, "script", "x = 2"), FilePath: path,
	}}
	err := repo.pull(time.Date(2026, 10, 21, 5, 0, 0, 0, time.UTC), now)
	if err == nil || errs.ExitCode(err) == 0 || !strings.Contains(err.Error(), "time zone") {
		t.Fatalf("pull error = %v, want a non-zero exit naming the time zone", err)
	}
	if n := site.versionCalls.Load(); n != 0 {
		t.Errorf("fetched Versions %d times without knowing the site time zone", n)
	}
	if head := gitRun(t, repo.dir, "rev-parse", "HEAD"); head != baseSHA {
		t.Errorf("HEAD moved to %s despite the failure", head)
	}
	if out := gitRun(t, repo.dir, "status", "--porcelain"); out != "" {
		t.Errorf("working tree changed:\n%s", out)
	}
	if after, _ := os.ReadFile(filepath.Join(repo.dir, ".weg", "site.toml")); string(after) != string(siteToml) {
		t.Errorf("last_sync was written despite the failure")
	}
}

// A git failure is not ignored. The replay goes to the site branch and
// never touches the index, so a stale index lock first stops the merge
// that brings the site branch in: the pull fails, HEAD and the working
// tree's site.toml are as they were, and the site branch holds the pulled
// commits, as after a git fetch.
func TestReconstructHistoryPullGitFailure(t *testing.T) {
	site := newFakeHistorySite(t)
	script := map[string]any{"doctype": "Server Script", "name": "Calc", "script": "x = 1"}
	path := "projects/server_script/calc.json"
	lastSync := time.Date(2026, 10, 20, 5, 0, 0, 0, time.UTC)
	repo := newHistoryRepo(t, site, lastSync,
		[]remote.Entity{{Type: remote.EntityServerScript, Name: "Calc", Module: "Projects", Data: script, FilePath: path}})
	baseSHA := gitRun(t, repo.dir, "rev-parse", "HEAD")
	siteToml, _ := os.ReadFile(filepath.Join(repo.dir, ".weg", "site.toml"))
	site.versions = []remote.VersionRecord{{
		Name: "v1", RefDoctype: "Server Script", Docname: "Calc",
		Owner: "a@example.com", Creation: "2026-10-20 09:00:00.000000", Data: `{"changed":[["script","x = 1","x = 2"]]}`,
	}}

	// A stale index lock makes every git write fail.
	writeFile(t, filepath.Join(repo.dir, ".git", "index.lock"), nil)
	now := []remote.Entity{{
		Type: remote.EntityServerScript, Name: "Calc", Module: "Projects",
		Data: copyDoc(script, "script", "x = 2"), FilePath: path,
	}}
	err := repo.pull(time.Date(2026, 10, 21, 5, 0, 0, 0, time.UTC), now)
	if err == nil || !strings.Contains(err.Error(), "index.lock") {
		t.Fatalf("pull error = %v, want the git failure", err)
	}
	removeAll(t, filepath.Join(repo.dir, ".git", "index.lock"))
	e, ok := errors.AsType[*errs.Error](err)
	if !ok || e.Code != errs.CodeGit || !strings.Contains(e.Message, "git merge") {
		t.Errorf("pull error = %v, want a git failure saying how to merge the site branch", err)
	}
	if head := gitRun(t, repo.dir, "rev-parse", "HEAD"); head != baseSHA {
		t.Errorf("HEAD moved to %s despite the failure", head)
	}
	if n := gitRun(t, repo.dir, "rev-list", "--count", baseSHA+"..weg/site/test"); n != "2" {
		t.Errorf("the site branch holds %s commits past the start, want the replayed one and the reconcile", n)
	}
	if after, _ := os.ReadFile(filepath.Join(repo.dir, ".weg", "site.toml")); string(after) != string(siteToml) {
		t.Errorf("last_sync was written despite the failure")
	}
}

// export.ReadCommittedFiles reads the export from HEAD, not the working tree, so
// local edits never leak into replayed site history.
func TestReadCommittedFiles(t *testing.T) {
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q")
	files, err := export.ReadCommittedFiles(t.Context(), newTestEngine(t).git, dir)
	if err != nil || len(files) != 0 {
		t.Fatalf("unborn HEAD: %v, %v", files, err)
	}

	write := func(p, s string) {
		mkdirAll(t, filepath.Dir(filepath.Join(dir, p)))
		writeFile(t, filepath.Join(dir, p), []byte(s))
	}
	write("projects/server_script/a.json", "{\n  \"name\": \"A\"\n}")
	write("custom/doctype/g/g.json", "{}")
	write(".weg/site.toml", "x")
	write(".weg/cache.json", "{}")
	write("notes.txt", "x")
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	write("projects/server_script/a.json", "local edit")

	files, err = export.ReadCommittedFiles(t.Context(), newTestEngine(t).git, dir)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	if strings.Join(paths, ",") != "custom/doctype/g/g.json,projects/server_script/a.json" {
		t.Errorf("paths = %v", paths)
	}
	if string(files["projects/server_script/a.json"]) != "{\n  \"name\": \"A\"\n}" {
		t.Errorf("content = %q, want the committed one", files["projects/server_script/a.json"])
	}
}

func TestFormatGitDate(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	tests := []struct {
		in   time.Time
		want string
	}{
		{time.Time{}, ""},
		{time.Date(2026, 10, 20, 9, 0, 0, 0, berlin), "2026-10-20T09:00:00+02:00"},
		{time.Date(2026, 11, 2, 9, 0, 0, 0, berlin), "2026-11-02T09:00:00+01:00"},
		{time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC), "2026-11-02T09:00:00Z"},
	}
	for _, tt := range tests {
		if got := formatGitDate(tt.in); got != tt.want {
			t.Errorf("formatGitDate(%v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// A pull that fails leaves the export as it was, so a rerun starts from
// the same committed export and replays the window once, instead of
// replaying it again on top of a partial result. Here an untracked file in
// a directory where the site adds a document stops the pull (exit 3)
// after the whole window was streamed; nothing of it is kept.
func TestReconstructHistoryPullFailedPullLeavesExportUnchanged(t *testing.T) {
	site := newFakeHistorySite(t)
	calc := map[string]any{"doctype": "Server Script", "name": "Calc", "script": "x = 1"}
	calcPath := "projects/server_script/calc.json"
	lastSync := time.Date(2026, 10, 20, 5, 0, 0, 0, time.UTC)
	repo := newHistoryRepo(t, site, lastSync,
		[]remote.Entity{{Type: remote.EntityServerScript, Name: "Calc", Module: "Projects", Data: calc, FilePath: calcPath}})
	baseSHA := gitRun(t, repo.dir, "rev-parse", "HEAD")

	newPath := "projects/server_script/fresh.json"
	fresh := map[string]any{
		"doctype": "Server Script", "name": "Fresh", "script": "y = 1",
		"owner": "b@example.com", "creation": "2026-10-20 10:00:00.000000",
	}
	now := []remote.Entity{
		{
			Type: remote.EntityServerScript, Name: "Calc", Module: "Projects", Data: copyDoc(calc, "script", "x = 2"),
			FilePath: calcPath,
		},
		{Type: remote.EntityServerScript, Name: "Fresh", Module: "Projects", Data: fresh, FilePath: newPath},
	}
	site.versions = []remote.VersionRecord{{
		Name: "v1", RefDoctype: "Server Script", Docname: "Calc",
		Owner: "a@example.com", Creation: "2026-10-20 09:00:00.000000", Data: `{"changed":[["script","x = 1","x = 2"]]}`,
	}}

	// Something in the way of the second commit's file.
	blocker := filepath.Join(repo.dir, newPath)
	mkdirAll(t, blocker)
	writeFile(t, filepath.Join(blocker, "x"), []byte("mine\n"))
	until := time.Date(2026, 10, 21, 5, 0, 0, 0, time.UTC)
	err := repo.pull(until, now)
	if errs.ExitCode(err) != errs.ExitRefused {
		t.Fatalf("pull error = %v, want a refusal for the blocked path", err)
	}
	if head := gitRun(t, repo.dir, "rev-parse", "HEAD"); head != baseSHA {
		t.Fatalf("HEAD = %s, want it left at %s", head, baseSHA)
	}
	if refs := gitRun(t, repo.dir, "for-each-ref", "refs/heads/weg", "refs/weg"); refs != "" {
		t.Fatalf("the failed pull left refs behind:\n%s", refs)
	}
	// The export is back as committed: no replayed content left in the
	// working tree or the index, last_sync unchanged.
	if out := gitRun(t, repo.dir, "status", "--porcelain", "--untracked-files=no"); out != "" {
		t.Fatalf("export not restored after the failed pull:\n%s", out)
	}

	removeAll(t, blocker)
	repo.config.Sync.LastSync = lastSync
	if err := repo.pull(until, now); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	var subjects []string
	for _, c := range repo.log(baseSHA) {
		subjects = append(subjects, c.author+" "+strings.Join(c.files, ","))
	}
	want := []string{"A " + calcPath, "B " + newPath, "Weg .weg/site.toml"}
	if strings.Join(subjects, "|") != strings.Join(want, "|") {
		t.Fatalf("after rerun: %v, want %v", subjects, want)
	}
}

// A replayed commit holds only its document: changes the user had staged
// are not credited to the site user.
func TestReconstructHistoryPullKeepsStagedWorkOutOfReplay(t *testing.T) {
	site := newFakeHistorySite(t)
	calc := map[string]any{"doctype": "Server Script", "name": "Calc", "script": "x = 1"}
	path := "projects/server_script/calc.json"
	repo := newHistoryRepo(t, site, time.Date(2026, 10, 20, 5, 0, 0, 0, time.UTC),
		[]remote.Entity{{Type: remote.EntityServerScript, Name: "Calc", Module: "Projects", Data: calc, FilePath: path}})
	baseSHA := gitRun(t, repo.dir, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(repo.dir, "notes.txt"), []byte("mine"))
	gitRun(t, repo.dir, "add", "notes.txt")

	site.versions = []remote.VersionRecord{{
		Name: "v1", RefDoctype: "Server Script", Docname: "Calc",
		Owner: "a@example.com", Creation: "2026-10-20 09:00:00.000000", Data: `{"changed":[["script","x = 1","x = 2"]]}`,
	}}
	now := []remote.Entity{{
		Type: remote.EntityServerScript, Name: "Calc", Module: "Projects",
		Data: copyDoc(calc, "script", "x = 2"), FilePath: path,
	}}
	if err := repo.pull(time.Date(2026, 10, 21, 5, 0, 0, 0, time.UTC), now); err != nil {
		t.Fatal(err)
	}
	log := repo.log(baseSHA)
	if len(log) == 0 || log[0].author != "A" || strings.Join(log[0].files, ",") != path {
		t.Fatalf("replayed commit = %+v, want only %s", log, path)
	}
	// Nor does the reconcile commit take it in: it stays staged.
	if repo.inHead("HEAD", "notes.txt") {
		t.Error("notes.txt was committed by the pull")
	}
	if st := gitRun(t, repo.dir, "status", "--porcelain", "--", "notes.txt"); st != "A  notes.txt" {
		t.Errorf("status of notes.txt = %q, want it still staged", st)
	}
}
