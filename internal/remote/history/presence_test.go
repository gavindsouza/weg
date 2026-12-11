package history

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gavindsouza/weg/internal/remote/site"
)

// servePresence answers the DocType list a fetch asks which Flow doctypes
// the site has, with those of have it asks about, and reports whether r was
// that call. A fake site of a test about something else answers it so.
func servePresence(t *testing.T, w http.ResponseWriter, r *http.Request, have ...string) bool {
	t.Helper()
	q := r.URL.Query()
	if r.URL.Path != "/api/resource/DocType" || !strings.Contains(q.Get("filters"), `["name","in",`) {
		return false
	}
	var filters [][]any
	if err := json.Unmarshal([]byte(q.Get("filters")), &filters); err != nil || len(filters) != 1 {
		t.Errorf("presence filters %s", q.Get("filters"))
	}
	rows := []map[string]any{}
	asked, _ := filters[0][2].([]any)
	for _, n := range asked {
		if name, _ := n.(string); slices.Contains(have, name) {
			rows = append(rows, map[string]any{"name": name})
		}
	}
	writeJSON(t, w, map[string]any{"data": rows})
	return true
}

// flowSite is a v16 site with the Flow Tool DocType only, whose list then
// answers 404 as if the DocType were removed during the run. It counts the
// requests by path.
type flowSite struct {
	t        *testing.T
	mu       sync.Mutex
	requests []string
}

func (s *flowSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, r.URL.Path)
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case servePresence(s.t, w, r, "Flow Tool"):
	case r.URL.Path == "/api/resource/Flow Tool":
		w.WriteHeader(http.StatusNotFound)
		writeJSON(s.t, w, map[string]any{"exc_type": "DoesNotExistError"})
	default:
		writeJSON(s.t, w, map[string]any{"data": []any{}})
	}
}

// flowOnly is a site config that syncs only the Flow types.
func flowOnly(url string) *site.SiteConfig {
	cfg := site.NewSiteConfig(url, "test")
	for _, def := range site.Entities() {
		*def.Setting(&cfg.Sync.Entities) = def.Presence == site.PresenceDocTypeListed
	}
	return cfg
}

// The presence call leaves out the Flow types the site does not list, and
// a Flow list answering 404 later makes that type absent too, without
// failing the fetch. A pull then keeps the committed files of an absent
// type and never asks the site about their records: a 404 for a DocType
// the site lacks is not a deletion.
func TestPresenceGate(t *testing.T) {
	fs := &flowSite{t: t}
	srv := httptest.NewServer(fs)
	defer srv.Close()
	f := NewFetcher(site.NewClient(srv.URL, "k", "s"), flowOnly(srv.URL))
	result, err := f.FetchAll(t.Context())
	if err != nil {
		t.Fatalf("FetchAll: %v", err)
	}
	if len(result.Entities) != 0 || len(result.Incomplete) != 0 {
		t.Errorf("entities %v, incomplete %v", result.Entities, result.Incomplete)
	}
	if got := f.enabledVersionedDoctypes(); len(got) != 0 {
		t.Errorf("Versions would be fetched for %v", got)
	}
	presence := 0
	for _, p := range fs.requests {
		switch {
		case p == "/api/resource/DocType":
			presence++
		case strings.Contains(p, "Flow") && p != "/api/resource/Flow Tool":
			t.Errorf("request for an absent type: %s", p)
		}
	}
	if presence != 1 {
		t.Errorf("the presence call was made %d times, want once", presence)
	}

	fs.requests = nil
	committed := map[string][]byte{
		"flow/flow_tool/count_users.json":           []byte(`{"name": "count_users"}`),
		"flow/flow_tool/count_users.py":             []byte("def main():\n    return 1\n"),
		"flow/flow_agent/helper.json":               []byte(`{"name": "Helper"}`),
		"flow/flow_agent/helper.instructions.jinja": []byte("Be brief."),
	}
	plan := f.PlanStale(t.Context(), result, StaleEvidence{Committed: committed, HasBaseline: true})
	if len(plan.Removals) != 0 {
		t.Errorf("removals: %v", plan.Removals)
	}
	want := []string{
		"flow/flow_agent/helper.json: the site has no DocType Flow Agent",
		"flow/flow_tool/count_users.json: the site has no DocType Flow Tool",
	}
	if !slices.Equal(plan.Kept, want) {
		t.Errorf("kept:\n%s\nwant:\n%s", strings.Join(plan.Kept, "\n"), strings.Join(want, "\n"))
	}
	if len(fs.requests) != 0 {
		t.Errorf("the plan asked the site: %v", fs.requests)
	}
}

// When the site cannot say which Flow doctypes it has, the fetch leaves
// them out and records why as incomplete, so no Flow file is removed.
func TestPresenceUnknown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/resource/DocType" {
			w.WriteHeader(http.StatusForbidden)
			writeJSON(t, w, map[string]any{"exc_type": "PermissionError"})
			return
		}
		if strings.Contains(r.URL.Path, "Flow") {
			t.Errorf("request for a Flow type: %s", r.URL)
		}
		writeJSON(t, w, map[string]any{"data": []any{}})
	}))
	defer srv.Close()
	result, err := NewFetcher(site.NewClient(srv.URL, "k", "s"), flowOnly(srv.URL)).FetchAll(t.Context())
	if err != nil {
		t.Fatalf("FetchAll: %v", err)
	}
	for _, def := range site.Entities() {
		if got := result.Incomplete[def.Type]; (def.Presence == site.PresenceDocTypeListed) != (len(got) == 1) {
			t.Errorf("%s incomplete: %v", def.Type, got)
		}
	}
}

// The Password fields of a type's live meta, its own and its child rows',
// are what its export leaves out; a per-DocType file's rows are documents
// of the type, so theirs are named under the rows key.
func TestSecretsFromMeta(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		field := func(name, typ, options string) map[string]any {
			return map[string]any{"fieldname": name, "fieldtype": typ, "options": options}
		}
		docs := map[string][]any{
			"Flow Agent": {
				map[string]any{"name": "Flow Agent", "fields": []any{
					field("title", "Data", ""), field("token", "Password", ""),
					field("tools", "Table MultiSelect", "Flow Agent Tool"),
				}},
				map[string]any{"name": "Flow Agent Tool", "fields": []any{
					field("tool", "Link", "Flow Tool"), field("key", "Password", ""),
				}},
			},
			"Custom Field": {map[string]any{"name": "Custom Field", "fields": []any{field("secret", "Password", "")}}},
		}[r.URL.Query().Get("doctype")]
		writeJSON(t, w, map[string]any{"docs": docs})
	}))
	defer srv.Close()
	f := NewFetcher(site.NewClient(srv.URL, "k", "s"), site.NewSiteConfig(srv.URL, "test"))
	agent, _ := site.Lookup(site.EntityFlowAgent)
	if got := f.secrets(t.Context(), agent); len(got) != 2 || !got["token"] || !got["tools.key"] {
		t.Errorf("Flow Agent secrets = %v", got)
	}
	cf, _ := site.Lookup(site.EntityCustomField)
	if got := f.secrets(t.Context(), cf); len(got) != 1 || !got["custom_fields.secret"] {
		t.Errorf("Custom Field secrets = %v", got)
	}
}

// The Flow types are filed under the fixed module Flow, so they are inside
// [scope] modules only when the scope is empty or names Flow.
func TestFlowScope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case servePresence(t, w, r, "Flow Tool"):
		case r.URL.Path == "/api/resource/Flow Tool":
			writeJSON(t, w, map[string]any{"data": []any{map[string]any{"name": "count_users"}}})
		case r.URL.Path == "/api/resource/Flow Tool/count_users":
			writeJSON(t, w, map[string]any{"data": map[string]any{"name": "count_users", "code": "x"}})
		default:
			writeJSON(t, w, map[string]any{"data": []any{}})
		}
	}))
	defer srv.Close()
	for _, tt := range []struct {
		scope []string
		want  string
	}{
		{nil, "flow/flow_tool/count_users.json"},
		{[]string{"Flow"}, "flow/flow_tool/count_users.json"},
		{[]string{"Selling"}, ""},
	} {
		cfg := flowOnly(srv.URL)
		cfg.Scope.Modules = tt.scope
		result, err := NewFetcher(site.NewClient(srv.URL, "k", "s"), cfg).FetchAll(t.Context())
		if err != nil {
			t.Fatalf("scope %v: %v", tt.scope, err)
		}
		var got []string
		for _, e := range result.Entities {
			got = append(got, e.FilePath)
		}
		if strings.Join(got, ",") != tt.want {
			t.Errorf("scope %v exports %v, want %q", tt.scope, got, tt.want)
		}
	}
}
