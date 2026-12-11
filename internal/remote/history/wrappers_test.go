package history

import (
	"maps"
	"slices"
	"testing"

	"github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/remote/site/sitetest"
)

// The exported Present, Meta and Secrets answer what a fetch's own presence
// check, meta read and Password lookup answer, for a push to use.
func TestExportedSiteReads(t *testing.T) {
	s := sitetest.New(t)
	s.SetMeta("Flow Agent", map[string]sitetest.Field{
		"agent_name": {Type: "Data"}, "api_key": {Type: "Password"},
		"tools": {Type: "Table", Options: "Flow Agent Tool"},
	})
	s.SetMeta("Flow Agent Tool", map[string]sitetest.Field{
		"tool": {Type: "Link", Options: "Flow Tool"}, "token": {Type: "Password"},
	})
	config := site.NewSiteConfig(s.URL(), "acme")
	agent, _ := site.Lookup(site.EntityFlowAgent)
	fetcher := func() *Fetcher { return NewFetcher(site.NewClient(s.URL(), "key", "secret"), config) }

	f := fetcher()
	if present, err := f.Present(t.Context(), agent); !present || err != nil {
		t.Errorf("Present = %v, %v on a site with Flow", present, err)
	}
	meta, ok := f.Meta(t.Context(), "Flow Agent Tool")
	if !ok || meta.Fields["tool"] != (site.Field{Type: "Link", Options: "Flow Tool"}) {
		t.Errorf("Meta(Flow Agent Tool) = %+v, %v", meta, ok)
	}
	if _, ok := f.Meta(t.Context(), "Flow Nothing"); ok {
		t.Error("Meta of a doctype the site lacks reads")
	}
	secrets := f.Secrets(t.Context(), agent)
	if got := slices.Sorted(maps.Keys(secrets)); !slices.Equal(got, []string{"api_key", "tools.token"}) {
		t.Errorf("Secrets = %v", got)
	}

	s.SetDocTypes()
	if present, err := fetcher().Present(t.Context(), agent); present || err != nil {
		t.Errorf("Present = %v, %v on a site without Flow", present, err)
	}
}

// FetchDocument reads one document and files it as a fetch does, says
// false for one the site lacks or files outside [scope], and returns any
// other failure instead of recording it.
func TestFetchDocument(t *testing.T) {
	s := sitetest.New(t)
	s.Seed("Server Script", "calc", map[string]any{"module": "Projects", "script": "x = 1"})
	config := site.NewSiteConfig(s.URL(), "acme")
	def, _ := site.Lookup(site.EntityServerScript)
	f := NewFetcher(site.NewClient(s.URL(), "key", "secret"), config)

	e, ok, err := f.FetchDocument(t.Context(), def, "calc")
	if err != nil || !ok || e.FilePath != "projects/server_script/calc.json" || e.Data["script"] != "x = 1" {
		t.Errorf("FetchDocument(calc) = %+v, %v, %v", e, ok, err)
	}
	if _, ok, err := f.FetchDocument(t.Context(), def, "gone"); ok || err != nil {
		t.Errorf("FetchDocument(gone) = %v, %v; want false without an error", ok, err)
	}
	s.FailOn("GET", "Server Script", "calc", 500, "Exception", "boom")
	if _, ok, err := f.FetchDocument(t.Context(), def, "calc"); ok || err == nil {
		t.Errorf("FetchDocument on a failing site = %v, %v; want the error", ok, err)
	}
	if len(f.incomplete) != 0 {
		t.Errorf("FetchDocument recorded the failure as a skip: %v", f.incomplete)
	}
	s.ClearFailures()
	config.Scope.Modules = []string{"Custom"}
	if _, ok, err := f.FetchDocument(t.Context(), def, "calc"); ok || err != nil {
		t.Errorf("FetchDocument outside the scope = %v, %v; want false", ok, err)
	}
}

// FetchRowsOf builds one DocType's per-DocType file as a fetch does, from
// the rows of that DocType only, and gives a DocType without rows an
// entity without rows at its path.
func TestFetchRowsOf(t *testing.T) {
	s := sitetest.New(t)
	s.Seed("DocType", "Note", map[string]any{"module": "Projects"})
	s.Seed("DocType", "Book", map[string]any{"module": "Projects"})
	for _, row := range []struct{ name, dt string }{{"Note-isbn", "Note"}, {"Book-pages", "Book"}} {
		s.Seed("Custom Field", row.name, map[string]any{"dt": row.dt, "fieldname": row.name, "is_system_generated": 0})
	}
	s.Seed("Custom Field", "Note-system", map[string]any{"dt": "Note", "fieldname": "system", "is_system_generated": 1})
	def, _ := site.Lookup(site.EntityCustomField)
	f := NewFetcher(site.NewClient(s.URL(), "key", "secret"), site.NewSiteConfig(s.URL(), "acme"))

	e, err := f.FetchRowsOf(t.Context(), def, "Note")
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := e.Data["custom_fields"].([]map[string]any)
	if e.FilePath != "projects/custom_field/note.json" || e.Data["doctype"] != "Note" ||
		len(rows) != 1 || rows[0]["name"] != "Note-isbn" {
		t.Errorf("FetchRowsOf(Note) = %+v", e)
	}
	e, err = f.FetchRowsOf(t.Context(), def, "Shelf")
	if rows, _ := e.Data["custom_fields"].([]map[string]any); err != nil || len(rows) != 0 ||
		e.FilePath != "_/custom_field/shelf.json" {
		t.Errorf("FetchRowsOf(Shelf) = %+v, %v; want no rows", e, err)
	}
}
