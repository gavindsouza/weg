package acceptance

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rogpeppe/go-internal/testscript"
)

// siteTimeZone is the time zone the fake site reports. Document times are
// wall-clock times in it, as Frappe stores them.
const siteTimeZone = "UTC"

// frappeTime is the layout Frappe uses for datetime fields.
const frappeTime = "2006-01-02 15:04:05.000000"

// fakeSite serves the Frappe REST endpoints weg reads and writes. Documents
// live in one store keyed "<doctype>/<name>"; Version and Deleted Document
// rows are ordinary documents of those doctypes. Requests the site does not
// know are logged and answer 404, so a failing script names what is missing.
type fakeSite struct {
	t      testscript.T
	server *httptest.Server

	mu   sync.Mutex
	docs map[string]map[string]any
	log  []string
	// clock is the last modified time handed out.
	clock time.Time
	// everyDoctype makes the meta of a doctype with no documents an empty
	// field list rather than a 404, as a real site has every doctype weg
	// exports. The demos set it so a clone prints no warning a real site
	// would not cause.
	everyDoctype bool
}

func newFakeSite(t testscript.T) *fakeSite {
	s := &fakeSite{t: t, docs: map[string]map[string]any{}}
	s.server = httptest.NewServer(http.HandlerFunc(s.handle))
	return s
}

// tick returns a modified time that is now, or just after the last one
// handed out, so modified values strictly increase and stay inside the
// window of a sync that follows.
func (s *fakeSite) tick() string {
	now := time.Now().UTC()
	if next := s.clock.Add(time.Microsecond); next.After(now) {
		now = next
	}
	s.clock = now
	return s.clock.Format(frappeTime)
}

// seed stores doc as <doctype>/<name>, filling the fields Frappe always has.
func (s *fakeSite) seed(doctype, name string, doc map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.tick()
	doc["doctype"] = doctype
	doc["name"] = name
	for field, value := range map[string]any{
		"owner": "Administrator", "modified_by": "Administrator",
		"creation": now, "modified": now, "docstatus": 0,
	} {
		if _, ok := doc[field]; !ok {
			doc[field] = value
		}
	}
	s.docs[doctype+"/"+name] = doc
}

// set changes one field of a stored document and bumps its modified time.
func (s *fakeSite) set(doctype, name, field, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.docs[doctype+"/"+name]
	if !ok {
		return fmt.Errorf("site has no %s %s", doctype, name)
	}
	doc[field] = value
	doc["modified"] = s.tick()
	return nil
}

// get returns one field of a stored document.
func (s *fakeSite) get(doctype, name, field string) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.docs[doctype+"/"+name]
	if !ok {
		return nil, fmt.Errorf("site has no %s %s", doctype, name)
	}
	return doc[field], nil
}

func (s *fakeSite) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.log)
}

func reply(w http.ResponseWriter, status int, v map[string]any) {
	data, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func (s *fakeSite) handle(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.log = append(s.log, r.Method+" "+r.URL.Path)
	s.mu.Unlock()

	if method, ok := strings.CutPrefix(r.URL.Path, "/api/method/"); ok {
		s.handleMethod(w, r, method)
		return
	}
	if rest, ok := strings.CutPrefix(r.URL.Path, "/api/resource/"); ok {
		doctype, name, isDoc := strings.Cut(rest, "/")
		if isDoc {
			s.handleDoc(w, r, doctype, name)
		} else {
			s.handleList(w, r, doctype)
		}
		return
	}
	s.unknown(w, r)
}

func (s *fakeSite) unknown(w http.ResponseWriter, r *http.Request) {
	s.t.Log(fmt.Sprintf("fake site: unexpected request %s %s", r.Method, r.URL))
	reply(w, http.StatusNotFound, map[string]any{"exc_type": "DoesNotExistError"})
}

func (s *fakeSite) handleMethod(w http.ResponseWriter, r *http.Request, method string) {
	switch method {
	case "frappe.ping":
		reply(w, http.StatusOK, map[string]any{"message": "pong"})
	case "frappe.utils.change_log.get_versions":
		reply(w, http.StatusOK, map[string]any{"message": map[string]any{
			"frappe": map[string]any{"title": "Frappe Framework", "version": "15.50.0"},
		}})
	case "frappe.client.get_single_value":
		reply(w, http.StatusOK, map[string]any{"message": siteTimeZone})
	case "frappe.client.get_time_zone":
		reply(w, http.StatusOK, map[string]any{"message": map[string]any{"time_zone": siteTimeZone}})
	case "frappe.client.get_list":
		s.handleGetList(w, r)
	case "frappe.desk.form.load.getdoctype":
		s.handleMeta(w, r.URL.Query().Get("doctype"))
	default:
		s.unknown(w, r)
	}
}

// handleMeta answers frappe.desk.form.load.getdoctype for a doctype the
// site has documents of: each field they carry, typed Int when its value is
// a number and Data otherwise, both of which a replay applies as recorded.
// Any other doctype answers 404, or no fields with everyDoctype.
func (s *fakeSite) handleMeta(w http.ResponseWriter, doctype string) {
	s.mu.Lock()
	types := map[string]string{}
	for key, doc := range s.docs {
		if !strings.HasPrefix(key, doctype+"/") {
			continue
		}
		for field, value := range doc {
			switch value.(type) {
			case float64, int:
				types[field] = "Int"
			default:
				types[field] = "Data"
			}
		}
	}
	everyDoctype := s.everyDoctype
	s.mu.Unlock()
	if len(types) == 0 && !everyDoctype {
		reply(w, http.StatusNotFound, map[string]any{"exc_type": "DoesNotExistError"})
		return
	}
	fields := []any{}
	for _, name := range slices.Sorted(maps.Keys(types)) {
		fields = append(fields, map[string]any{"fieldname": name, "fieldtype": types[name]})
	}
	reply(w, http.StatusOK, map[string]any{"docs": []any{map[string]any{"name": doctype, "fields": fields}}})
}

// handleGetList answers frappe.client.get_list, whose arguments come in
// the body rather than the query.
func (s *fakeSite) handleGetList(w http.ResponseWriter, r *http.Request) {
	var body map[string]json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		reply(w, http.StatusBadRequest, map[string]any{"exc": err.Error()})
		return
	}
	var doctype string
	if err := json.Unmarshal(body["doctype"], &doctype); err != nil {
		reply(w, http.StatusBadRequest, map[string]any{"exc": "get_list without a doctype"})
		return
	}
	q := url.Values{}
	for _, arg := range []string{"fields", "filters", "order_by", "limit_start", "limit_page_length"} {
		if raw, ok := body[arg]; ok {
			var str string
			if json.Unmarshal(raw, &str) == nil {
				q.Set(arg, str)
			} else {
				q.Set(arg, string(raw))
			}
		}
	}
	rows, err := s.list(doctype, q)
	if err != nil {
		reply(w, http.StatusBadRequest, map[string]any{"exc": err.Error()})
		return
	}
	reply(w, http.StatusOK, map[string]any{"message": rows})
}

func (s *fakeSite) handleDoc(w http.ResponseWriter, r *http.Request, doctype, name string) {
	key := doctype + "/" + name
	switch r.Method {
	case http.MethodGet:
		s.mu.Lock()
		doc, ok := s.docs[key]
		doc = maps.Clone(doc)
		s.mu.Unlock()
		if !ok {
			reply(w, http.StatusNotFound, map[string]any{"exc_type": "DoesNotExistError"})
			return
		}
		reply(w, http.StatusOK, map[string]any{"data": doc})
	case http.MethodPut:
		s.write(w, r, doctype, name)
	default:
		s.unknown(w, r)
	}
}

func (s *fakeSite) handleList(w http.ResponseWriter, r *http.Request, doctype string) {
	switch r.Method {
	case http.MethodGet:
		rows, err := s.list(doctype, r.URL.Query())
		if err != nil {
			s.t.Log(fmt.Sprintf("fake site: %s %s: %v", r.Method, r.URL, err))
			reply(w, http.StatusBadRequest, map[string]any{"exc": err.Error()})
			return
		}
		reply(w, http.StatusOK, map[string]any{"data": rows})
	case http.MethodPost:
		s.write(w, r, doctype, "")
	default:
		s.unknown(w, r)
	}
}

// write merges the request body into <doctype>/<name>, creating it when it
// does not exist. A POST names the document in its body.
func (s *fakeSite) write(w http.ResponseWriter, r *http.Request, doctype, name string) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		reply(w, http.StatusBadRequest, map[string]any{"exc": err.Error()})
		return
	}
	if name == "" {
		name, _ = body["name"].(string)
	}
	if name == "" {
		reply(w, http.StatusBadRequest, map[string]any{"exc": "fake site: POST without a name"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := doctype + "/" + name
	doc := s.docs[key]
	if doc == nil {
		doc = map[string]any{"doctype": doctype, "name": name, "creation": s.tick()}
		s.docs[key] = doc
	}
	for field, value := range body {
		doc[field] = value
	}
	doc["modified"] = s.tick()
	reply(w, http.StatusOK, map[string]any{"data": doc})
}

// list answers a list request: filters (a dict of equalities or a list of
// [doctype, field, op, value]), order_by, paging and fields.
func (s *fakeSite) list(doctype string, q url.Values) ([]map[string]any, error) {
	filters, err := parseFilters(q.Get("filters"))
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	rows := []map[string]any{}
	for key, doc := range s.docs {
		if strings.HasPrefix(key, doctype+"/") && filters.match(doc) {
			rows = append(rows, maps.Clone(doc))
		}
	}
	s.mu.Unlock()
	sortRows(rows, q.Get("order_by"))
	start, _ := strconv.Atoi(q.Get("limit_start"))
	start = min(max(start, 0), len(rows))
	end := len(rows)
	if size, err := strconv.Atoi(q.Get("limit_page_length")); err == nil && size > 0 {
		end = min(start+size, len(rows))
	}
	return project(rows[start:end], q.Get("fields"))
}

type filter struct {
	field string
	op    string
	value any
}

type filters []filter

func parseFilters(raw string) (filters, error) {
	if raw == "" {
		return nil, nil
	}
	var dict map[string]any
	if json.Unmarshal([]byte(raw), &dict) == nil {
		var out filters
		for field, value := range dict {
			if pair, ok := value.([]any); ok && len(pair) == 2 {
				op, _ := pair[0].(string)
				out = append(out, filter{field, op, pair[1]})
				continue
			}
			out = append(out, filter{field, "=", value})
		}
		return out, nil
	}
	var list [][]any
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, fmt.Errorf("filters are neither a dict nor a list: %w", err)
	}
	out := make(filters, 0, len(list))
	for _, f := range list {
		if len(f) == 3 {
			f = append([]any{nil}, f...)
		}
		if len(f) != 4 {
			return nil, fmt.Errorf("filter %v has %d parts", f, len(f))
		}
		field, _ := f[1].(string)
		op, _ := f[2].(string)
		out = append(out, filter{field, op, f[3]})
	}
	return out, nil
}

func (fs filters) match(doc map[string]any) bool {
	for _, f := range fs {
		if !f.match(doc[f.field]) {
			return false
		}
	}
	return true
}

func (f filter) match(got any) bool {
	g, v := fmt.Sprint(got), fmt.Sprint(f.value)
	switch strings.ToLower(f.op) {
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
		return in == (strings.ToLower(f.op) == "in")
	case "like":
		return strings.Contains(g, strings.Trim(v, "%"))
	default:
		return false
	}
}

// sortRows orders rows by an order_by such as "creation asc, name asc".
// Without one, rows come in name order, so lists are stable.
func sortRows(rows []map[string]any, orderBy string) {
	type key struct {
		field string
		desc  bool
	}
	keys := []key{}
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

// project keeps only the requested fields; no fields or "*" keeps all.
func project(rows []map[string]any, raw string) ([]map[string]any, error) {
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
