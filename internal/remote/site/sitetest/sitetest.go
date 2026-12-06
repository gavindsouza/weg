// Package sitetest is a fake Frappe site for tests of clone, pull and push.
//
// It serves the REST endpoints weg reads and writes from an in-memory store
// and refuses writes the way Frappe does: an update that is missing its
// modified or carries a stale one, a Link to a document that does not exist,
// a duplicate insert and the delete of a document another one links to.
// Every request is logged, and a request no handler knows answers 404 and
// fails the test, so a missing handler is never silent.
//
// Writes do not create Version rows, as on a real site (Frappe records no
// Version on insert and the REST update of the spike is not tracked). A pull
// sees a pushed change through its reconcile commit, which compares the
// documents the site holds with the site branch.
package sitetest

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// timeZone is the time zone the site reports; document times are wall-clock
// times in it, as Frappe stores them.
const timeZone = "UTC"

// frappeTime is the layout Frappe uses for datetime fields.
const frappeTime = "2006-01-02 15:04:05.000000"

// flowDoctypes are the doctypes a v16 site lists that a v15 site lacks.
var flowDoctypes = []string{"Flow Agent", "Flow Tool", "Flow Trigger", "Flow Skill"}

// Request is one request the site received, as the site decoded it.
type Request struct {
	Method string
	// Path is the decoded URL path.
	Path string
	// Query is the decoded raw query.
	Query string
	// Body is the JSON object of the request body; nil without one.
	Body map[string]any
}

// Field is the part of a DocType field the site's meta serves.
type Field struct {
	Type    string
	Options string
}

type linkRule struct {
	doctype, table, field, target string
}

type failRule struct {
	method, doctype, name string
	status                int
	excType, message      string
}

// Site is a fake Frappe site served over HTTP.
type Site struct {
	tb     testing.TB
	server *httptest.Server

	mu      sync.Mutex
	docs    map[string]map[string]any // keyed "<doctype>/<name>"
	log     []Request
	version string
	metas   map[string]map[string]Field
	links   []linkRule
	fails   []failRule
	before  func(Request)
	clock   time.Time
	counter int
}

// New starts a site that answers like Frappe v16 with the Flow doctypes
// installed, and closes it when the test ends.
func New(tb testing.TB) *Site {
	tb.Helper()
	s := &Site{tb: tb, docs: map[string]map[string]any{}, metas: map[string]map[string]Field{}}
	s.server = httptest.NewServer(http.HandlerFunc(s.handle))
	tb.Cleanup(s.server.Close)
	s.SetVersion("16.60.0")
	s.Seed("Module Def", "Projects", map[string]any{"app_name": "frappe", "module_name": "Projects"})
	s.SetDocTypes(flowDoctypes...)
	return s
}

// URL is the base URL of the site.
func (s *Site) URL() string { return s.server.URL }

// SetVersion sets the Frappe version the site reports.
func (s *Site) SetVersion(v string) {
	s.mu.Lock()
	s.version = v
	s.mu.Unlock()
	s.Seed("Installed Application", "frappe", map[string]any{"app_name": "frappe", "app_version": v})
}

// SetDocTypes replaces the DocType rows the site lists. Without the Flow
// doctypes the site looks like v15.
func (s *Site) SetDocTypes(names ...string) {
	s.mu.Lock()
	for key := range s.docs {
		if strings.HasPrefix(key, "DocType/") {
			delete(s.docs, key)
		}
	}
	s.mu.Unlock()
	for _, name := range names {
		s.Seed("DocType", name, map[string]any{})
	}
}

// Seed stores doc as <doctype>/<name>, filling owner, modified_by, creation,
// modified and docstatus when doc has none of them.
func (s *Site) Seed(doctype, name string, doc map[string]any) {
	s.tb.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	doc = s.normalize(doc)
	doc["doctype"] = doctype
	doc["name"] = name
	now := s.tick()
	for field, value := range map[string]any{
		"owner": "Administrator", "modified_by": "Administrator",
		"creation": now, "modified": now, "docstatus": float64(0),
	} {
		if _, ok := doc[field]; !ok {
			doc[field] = value
		}
	}
	s.docs[doctype+"/"+name] = doc
}

// Set changes one field of a stored document and bumps its modified; a
// document the site does not hold fails the test.
func (s *Site) Set(doctype, name, field string, value any) {
	s.tb.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.docs[doctype+"/"+name]
	if !ok {
		s.tb.Fatalf("sitetest: site has no %s %s", doctype, name)
		return
	}
	doc[field] = s.normalize(map[string]any{"v": value})["v"]
	doc["modified"] = s.tick()
}

// Get returns a copy of a stored document.
func (s *Site) Get(doctype, name string) (map[string]any, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.docs[doctype+"/"+name]
	if !ok {
		return nil, false
	}
	return s.normalize(doc), true
}

// Requests returns every request received so far, oldest first.
func (s *Site) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.log)
}

// Writes returns the POST, PUT and DELETE requests received so far.
func (s *Site) Writes() []Request {
	var out []Request
	for _, r := range s.Requests() {
		if slices.Contains([]string{http.MethodPost, http.MethodPut, http.MethodDelete}, r.Method) {
			out = append(out, r)
		}
	}
	return out
}

// SetMeta sets the field meta the site serves for doctype. A child table's
// meta is set the same way, under its own doctype.
func (s *Site) SetMeta(doctype string, fields map[string]Field) {
	s.mu.Lock()
	s.metas[doctype] = maps.Clone(fields)
	s.mu.Unlock()
}

// Link declares doctype.field a Link to target: a write naming a document
// that does not exist is refused, and a document that is linked cannot be
// deleted.
func (s *Site) Link(doctype, field, target string) {
	s.mu.Lock()
	s.links = append(s.links, linkRule{doctype: doctype, field: field, target: target})
	s.mu.Unlock()
}

// LinkRow declares field of the rows in doctype's table a Link to target.
func (s *Site) LinkRow(doctype, table, field, target string) {
	s.mu.Lock()
	s.links = append(s.links, linkRule{doctype: doctype, table: table, field: field, target: target})
	s.mu.Unlock()
}

// FailOn makes a request with method on doctype and name answer status with
// excType and message, before the site looks at it. An empty name matches
// every document of the doctype.
func (s *Site) FailOn(method, doctype, name string, status int, excType, message string) {
	s.mu.Lock()
	s.fails = append(s.fails, failRule{method, doctype, name, status, excType, message})
	s.mu.Unlock()
}

// ClearFailures removes every FailOn, as when a site recovers between runs.
func (s *Site) ClearFailures() {
	s.mu.Lock()
	s.fails = nil
	s.mu.Unlock()
}

// BeforeWrite sets a hook called with each write request before the site
// handles it, without the site locked, so the hook may change the site: a
// change between a preflight and a write.
func (s *Site) BeforeWrite(fn func(Request)) {
	s.mu.Lock()
	s.before = fn
	s.mu.Unlock()
}

// tick returns a modified time that is now, or just after the last one
// handed out, so modified values strictly increase. The caller holds mu.
func (s *Site) tick() string {
	now := time.Now().UTC()
	if next := s.clock.Add(time.Microsecond); next.After(now) {
		now = next
	}
	s.clock = now
	return now.Format(frappeTime)
}

// normalize returns a deep copy of doc as JSON decodes it, so stored values
// are what travels over the wire.
func (s *Site) normalize(doc map[string]any) map[string]any {
	data, err := json.Marshal(doc)
	if err != nil {
		s.tb.Fatalf("sitetest: %v", err)
	}
	out := map[string]any{}
	if err := json.Unmarshal(data, &out); err != nil {
		s.tb.Fatalf("sitetest: %v", err)
	}
	return out
}

// nextName returns a generated name. The caller holds mu.
func (s *Site) nextName(prefix string) string {
	s.counter++
	return fmt.Sprintf("%s%010x", prefix, s.counter)
}

// query decodes a raw query for the log.
func query(raw string) string {
	decoded, err := url.QueryUnescape(raw)
	if err != nil {
		return raw
	}
	return decoded
}
