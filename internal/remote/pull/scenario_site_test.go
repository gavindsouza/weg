package pull

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/run"
)

// scenarioSite is a whole fake Frappe site for end-to-end clone and pull
// scenarios. It wraps fakeHistorySite, which serves the Version rows,
// Deleted Document rows, documents, users and time zone, and adds what the
// rest of a run reads: the ping, the Frappe version, the installed apps, the
// Module Def list and a list of every doctype held in docs. Requests no
// handler knows answer 404 and fail the test.
type scenarioSite struct {
	*fakeHistorySite
	srv *httptest.Server

	mu sync.Mutex
	// version is what frappe.utils.change_log.get_versions reports for
	// Frappe.
	version string
	// apps and modules are the Installed Application and Module Def rows.
	apps, modules []map[string]any
	// clock, when set, is the site's time, sent in every Date header.
	clock time.Time
	// status maps a request path to the HTTP status it answers with.
	status map[string]int
	// beforePage is called before each list page of doctype is answered,
	// with the page's offset, so a test can change the site between pages.
	beforePage func(doctype string, start int)
	log        []string
}

func newScenarioSite(t *testing.T) *scenarioSite {
	t.Helper()
	s := &scenarioSite{
		fakeHistorySite: newFakeHistorySite(t),
		version:         "15.1.0",
		apps:            []map[string]any{{"app_name": "frappe", "app_version": "15.1.0"}},
		modules:         []map[string]any{{"name": "Projects", "app_name": "frappe", "module_name": "Projects"}},
		status:          map[string]int{},
	}
	s.docs = map[string]map[string]any{}
	s.srv = httptest.NewServer(http.HandlerFunc(s.handleScenario))
	t.Cleanup(s.srv.Close)
	return s
}

// requests returns "<method> <path>?<query>" for every request so far, the
// path and query decoded.
func (s *scenarioSite) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.log)
}

func (s *scenarioSite) handleScenario(w http.ResponseWriter, r *http.Request) {
	query, _ := url.QueryUnescape(r.URL.RawQuery)
	s.mu.Lock()
	s.log = append(s.log, r.Method+" "+r.URL.Path+"?"+query)
	status, clock := s.status[r.URL.Path], s.clock
	s.mu.Unlock()

	if !clock.IsZero() {
		w.Header().Set("Date", clock.UTC().Format(http.TimeFormat))
	}
	if s.failWith(w, status) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/api/method/frappe.ping":
		s.reply(w, map[string]any{"message": "pong"})
	case "/api/method/frappe.utils.change_log.get_versions":
		s.reply(w, map[string]any{"message": map[string]any{"frappe": map[string]any{"version": s.version}}})
	case "/api/method/frappe.client.get_list":
		s.reply(w, map[string]any{"message": s.apps})
	case "/api/resource/Module Def":
		s.reply(w, map[string]any{"data": s.modules})
	case "/api/resource/Version", "/api/resource/User", "/api/resource/Deleted Document":
		s.handle(w, r)
	default:
		doctype, isList := strings.CutPrefix(r.URL.Path, "/api/resource/")
		if !isList || strings.Contains(doctype, "/") || r.Method != http.MethodGet || isListProbe(r.URL.Query()) {
			s.handle(w, r)
			return
		}
		rows, err := s.list(doctype, r.URL.Query())
		if err != nil {
			s.t.Errorf("fake site: %s: %v", r.URL, err)
			w.WriteHeader(http.StatusBadRequest)
			s.reply(w, map[string]any{"exc": err.Error()})
			return
		}
		s.reply(w, map[string]any{"data": rows})
	}
}

// list answers a list request: filters (a dict of equalities or a list of
// [doctype, field, op, value]), order_by (modified desc when absent, as
// Frappe does), paging and fields. A doctype the site holds no document of
// lists empty.
func (s *scenarioSite) list(doctype string, q url.Values) ([]map[string]any, error) {
	filters, err := parseSiteFilters(q.Get("filters"))
	if err != nil {
		return nil, err
	}
	start, _ := strconv.Atoi(q.Get("limit_start"))
	if s.beforePage != nil {
		s.beforePage(doctype, start)
	}
	var rows []map[string]any
	for key, doc := range s.docs {
		if strings.HasPrefix(key, doctype+"/") && filters.match(doc) {
			rows = append(rows, maps.Clone(doc))
		}
	}
	orderBy := q.Get("order_by")
	if orderBy == "" {
		orderBy = "modified desc"
	}
	sortSiteRows(rows, orderBy)
	start = min(max(start, 0), len(rows))
	end := len(rows)
	if size, err := strconv.Atoi(q.Get("limit_page_length")); err == nil && size > 0 {
		end = min(start+size, len(rows))
	}
	return projectFields(rows[start:end], q.Get("fields"))
}

type siteFilter struct {
	field string
	op    string
	value any
}

type siteFilters []siteFilter

func parseSiteFilters(raw string) (siteFilters, error) {
	if raw == "" {
		return nil, nil
	}
	var dict map[string]any
	if json.Unmarshal([]byte(raw), &dict) == nil {
		var out siteFilters
		for field, value := range dict {
			if pair, ok := value.([]any); ok && len(pair) == 2 {
				op, _ := pair[0].(string)
				out = append(out, siteFilter{field, op, pair[1]})
				continue
			}
			out = append(out, siteFilter{field, "=", value})
		}
		return out, nil
	}
	var list [][]any
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, fmt.Errorf("filters are neither a dict nor a list: %w", err)
	}
	out := make(siteFilters, 0, len(list))
	for _, f := range list {
		if len(f) == 3 {
			f = append([]any{nil}, f...)
		}
		if len(f) != 4 {
			return nil, fmt.Errorf("filter %v has %d parts", f, len(f))
		}
		field, _ := f[1].(string)
		op, _ := f[2].(string)
		out = append(out, siteFilter{field, op, f[3]})
	}
	return out, nil
}

func (fs siteFilters) match(doc map[string]any) bool {
	for _, f := range fs {
		if !f.match(doc[f.field]) {
			return false
		}
	}
	return true
}

func (f siteFilter) match(got any) bool {
	g, v := fmt.Sprint(got), fmt.Sprint(f.value)
	switch op := strings.ToLower(f.op); op {
	case "=", "":
		return g == v
	case "!=":
		return g != v
	case ">":
		return g > v
	case ">=":
		return g >= v
	case "<":
		return g < v
	case "<=":
		return g <= v
	case "in", "not in":
		in := false
		if values, ok := f.value.([]any); ok {
			for _, value := range values {
				in = in || fmt.Sprint(value) == g
			}
		}
		return in == (op == "in")
	case "like":
		return strings.Contains(g, strings.Trim(v, "%"))
	default:
		return false
	}
}

// sortSiteRows orders rows by an order_by such as "creation asc, name asc",
// with name as the last tie-break.
func sortSiteRows(rows []map[string]any, orderBy string) {
	type key struct {
		field string
		desc  bool
	}
	var keys []key
	for part := range strings.SplitSeq(orderBy, ",") {
		fields := strings.Fields(part)
		if len(fields) == 0 {
			continue
		}
		keys = append(keys, key{strings.Trim(fields[0], "`"), len(fields) > 1 && strings.EqualFold(fields[1], "desc")})
	}
	keys = append(keys, key{field: "name"})
	sort.SliceStable(rows, func(i, j int) bool {
		for _, k := range keys {
			a, b := fmt.Sprint(rows[i][k.field]), fmt.Sprint(rows[j][k.field])
			if a != b {
				return (a < b) != k.desc
			}
		}
		return false
	})
}

// projectFields keeps only the requested fields; none or "*" keeps all.
func projectFields(rows []map[string]any, raw string) ([]map[string]any, error) {
	if raw == "" {
		return rows, nil
	}
	var fields []string
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		return nil, fmt.Errorf("fields are not a list of names: %w", err)
	}
	if slices.Contains(fields, "*") {
		return rows, nil
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		picked := map[string]any{}
		for _, field := range fields {
			if v, ok := row[field]; ok {
				picked[field] = v
			}
		}
		out = append(out, picked)
	}
	return out, nil
}

// scenario is a clone and its pulls of one scenarioSite, in a temp dir,
// through real git that reads no configuration of this machine.
type scenario struct {
	t    *testing.T
	site *scenarioSite
	dir  string // the export
}

func newScenario(t *testing.T) *scenario {
	t.Helper()
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME": "Test", "GIT_AUTHOR_EMAIL": "test@example.com",
		"GIT_COMMITTER_NAME": "Test", "GIT_COMMITTER_EMAIL": "test@example.com",
		"GIT_AUTHOR_DATE": fixedGitDate, "GIT_COMMITTER_DATE": fixedGitDate,
	} {
		t.Setenv(k, v)
	}
	return &scenario{t: t, site: newScenarioSite(t), dir: filepath.Join(t.TempDir(), "site")}
}

// clone clones the site into sc.dir with the site's API key. Only the
// Server Script list is read, as in cloneExcludes.
func (sc *scenario) clone(opts CloneOptions) error {
	sc.t.Helper()
	opts.APIKey, opts.APISecret, opts.NonInteractive = "key", "secret", true
	opts.Exclude, opts.Runner = cloneExcludes, run.Exec{}
	if opts.Events == nil {
		opts.Events = &recorder{}
	}
	return Clone(sc.t.Context(), []string{sc.site.srv.URL, sc.dir}, opts)
}

// pull pulls in the export. It changes into it first, as the command does.
func (sc *scenario) pull(opts PullOptions) (*DryRun, error) {
	sc.t.Helper()
	sc.t.Chdir(sc.dir)
	if opts.Runner == nil {
		opts.Runner = run.Exec{}
	}
	if opts.Events == nil {
		opts.Events = &recorder{}
	}
	return Pull(sc.t.Context(), opts)
}

// snapshot is everything a clone or pull may change in the export: the
// branch HEAD names, the refs, the index, git status and every file's bytes
// (site.toml among them).
func (sc *scenario) snapshot() map[string]string {
	sc.t.Helper()
	return exportState(sc.t, sc.dir)
}

// cancelOnStep is a Sink that cancels a run when it sees the step text.
type cancelOnStep struct {
	recorder
	text   string
	cancel func()
}

func (c *cancelOnStep) Event(ev Event) {
	c.recorder.Event(ev)
	if ev.Kind == EventStep && ev.Text == c.text {
		c.cancel()
	}
}
