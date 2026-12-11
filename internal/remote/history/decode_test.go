package history

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gavindsouza/weg/internal/remote/site"
)

// fields builds a meta from "<fieldname>", "<fieldtype>", "<options>" triples.
func fields(triples ...string) site.Meta {
	m := site.Meta{Fields: map[string]site.Field{}}
	for i := 0; i+2 < len(triples); i += 3 {
		m.Fields[triples[i]] = site.Field{Type: triples[i+1], Options: triples[i+2]}
	}
	return m
}

// testMeta is the field meta of the doctypes the package's tests replay,
// typed as Frappe declares them, and of Test Doc, whose rows are Test Rows.
func testMeta() map[string]site.Meta {
	titled := fields()
	titled.TitleInLink = true
	return map[string]site.Meta{
		"Test Doc": fields("label", "Data", "", "module", "Link", "Module Def", "script", "Code", "",
			"n", "Int", "", "fields", "Table", "Test Row", "owner_title", "Link", "Titled"),
		"Test Row": fields("label", "Data", "", "fieldname", "Data", ""),
		"Server Script": fields("script", "Code", "", "disabled", "Check", "",
			"reference_doctype", "Link", "DocType", "module", "Link", "Module Def"),
		"Client Script": fields("script", "Code", "", "dt", "Link", "DocType", "enabled", "Check", "",
			"view", "Select", ""),
		"Custom Field": fields("dt", "Link", "DocType", "fieldname", "Data", "", "label", "Data", "",
			"hidden", "Check", "", "insert_after", "Select", "", "description", "Text", ""),
		"Property Setter": fields("value", "Small Text", ""),
		"Report":          fields("disabled", "Check", "", "columns", "Table", "Report Column"),
		"Report Column":   fields("width", "Int", ""),
		"DocType":         fields("module", "Link", "Module Def", "fields", "Table", "DocField"),
		"DocField":        fields("label", "Data", "", "fieldname", "Data", ""),
		"Module Def":      fields(),
		"Titled":          titled,
	}
}

// testDoc is the decoder of Test Doc's fields.
func testDoc(t *testing.T) decoder {
	t.Helper()
	return newTestFetcher(t).decoderOf(t.Context(), "Test Doc")
}

// Each fieldtype reads its recorded value back as Frappe's format_value
// left it: text gets its newlines back, raw and Int values are kept or made
// numbers, and every formatted type is skipped.
func TestDecode(t *testing.T) {
	tests := []struct {
		fieldtype string
		value     any
		want      any
		ok        bool
	}{
		{"Text", "a<br>b", "a\nb", true},
		{"Small Text", "a<br>b<br>c", "a\nb\nc", true},
		{"Long Text", "a<br><br>b<br>", "a\n\nb\n", true},
		{"Long Text", "a\r<br>b", "a\r\nb", true},
		{"Long Text", "one line", "one line", true},
		{"Long Text", "a\n<br>b", "a\n<br>b", true}, // held <br: stored as is
		{"Text", "<p>a</p>", "<p>a</p>", true},
		{"Text", "a<br/>b", "a<br/>b", true},
		{"Text", nil, nil, true},
		{"Code", "a<br>b", "a<br>b", true},
		{"Code", "\tx = 1  \n\n\ny\t\n", "\tx = 1  \n\n\ny\t\n", true},
		{"HTML Editor", "<p>a<br>b</p>", "<p>a<br>b</p>", true},
		{"Text Editor", "<div>a<br>b</div>", "<div>a<br>b</div>", true},
		{"Markdown Editor", "a<br>b", "a<br>b", true},
		{"JSON", `{"a": "b<br>c"}`, `{"a": "b<br>c"}`, true},
		{"Data", "3", "3", true},
		{"Check", float64(1), float64(1), true},
		{"Link", "Sales Order", "Sales Order", true},
		{"Int", "3", float64(3), true},
		{"Int", "-12", float64(-12), true},
		{"Int", float64(0), float64(0), true},
		{"Int", "", "", true},
		{"Select", "Liste", nil, false},
		{"Date", "20-10-2026", nil, false},
		{"Datetime", "20-10-2026 09:00:00", nil, false},
		{"Time", "09:00:00", nil, false},
		{"Float", "1,234.5", nil, false},
		{"Currency", "€ 1.234,50", nil, false},
		{"Percent", "50.0%", nil, false},
		{"Duration", "1h", nil, false},
		{"Dynamic Link", "Sales Order", nil, false},
		{"", "unknown", nil, false},
	}
	for _, tt := range tests {
		got, ok := decode(tt.fieldtype, tt.value)
		if ok != tt.ok || got != tt.want {
			t.Errorf("decode(%q, %#v) = %#v, %v; want %#v, %v", tt.fieldtype, tt.value, got, ok, tt.want, tt.ok)
		}
	}
}

// A decoder reads a field by its type in the doctype's meta: a Link to a
// doctype that shows its title is skipped, a child table's rows are read by
// their own doctype's meta, a field the meta lacks is skipped, and name and
// docstatus are read as stored.
func TestDecoderFieldTypes(t *testing.T) {
	dec := testDoc(t)
	tests := []struct {
		dec   decoder
		field string
		value any
		want  any
		ok    bool
	}{
		{dec, "module", "Custom", "Custom", true},
		{dec, "owner_title", "Alice Doe", nil, false},
		{dec, "n", "4", float64(4), true},
		{dec, "gone", "x", nil, false},
		{dec, "name", "Renamed", "Renamed", true},
		{dec, "docstatus", float64(1), float64(1), true},
		{dec.child("fields"), "label", "A<br>B", "A<br>B", true},
		{dec.child("label"), "label", "A", nil, false},
		{dec.child("missing"), "name", "r1", "r1", true},
	}
	for _, tt := range tests {
		got, ok := tt.dec.value(tt.field, tt.value)
		if ok != tt.ok || got != tt.want {
			t.Errorf("%s.%s: value(%#v) = %#v, %v; want %#v, %v",
				tt.dec.doctype, tt.field, tt.value, got, ok, tt.want, tt.ok)
		}
	}
}

// A doctype whose meta the site will not serve is asked for once, named in
// metaUnread, and then has every field but name and docstatus skipped. A
// readable meta is read once, with its child tables'.
func TestFieldTypesReadsEachDoctypeOnce(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("doctype") == "Locked" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"exc_type":"PermissionError"}`))
			return
		}
		_, _ = w.Write([]byte(`{"docs":[` +
			`{"name":"Open","fields":[{"fieldname":"rows","fieldtype":"Table","options":"Open Row"}]},` +
			`{"name":"Open Row","fields":[{"fieldname":"note","fieldtype":"Long Text"}]}]}`))
	}))
	defer srv.Close()
	f := NewFetcher(site.NewClient(srv.URL, "k", "s"), site.NewSiteConfig(srv.URL, "test"))

	locked := f.decoderOf(t.Context(), "Locked")
	for range 3 {
		if v, ok := locked.value("script", "x"); ok {
			t.Errorf("a field of an unreadable doctype read as %#v", v)
		}
	}
	if v, ok := locked.value("name", "N"); !ok || v != "N" {
		t.Errorf("name of an unreadable doctype = %#v, %v", v, ok)
	}
	open := f.decoderOf(t.Context(), "Open")
	for range 2 {
		if v, ok := open.child("rows").value("note", "a<br>b"); !ok || v != "a\nb" {
			t.Errorf("a child row's Long Text = %#v, %v", v, ok)
		}
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("%d meta requests, want 2 (one per doctype)", n)
	}
	if len(f.metaUnread) != 1 || !strings.HasPrefix(f.metaUnread[0], "Locked (") {
		t.Errorf("metaUnread = %q", f.metaUnread)
	}
}

// Undoing a Version reads its old values like applying it reads its new
// ones: a skipped field keeps the value it has.
func TestRevertVersionSkipsFormattedFields(t *testing.T) {
	dec := newTestFetcher(t).decoderOf(t.Context(), "Client Script")
	state := map[string]any{"view": "List", "script": "b()"}
	data := diff(t, `{"changed":[["view","Formulaire","Liste"],["script","a()","b()"]]}`)
	state = revertVersion(state, data, dec)
	if state["view"] != "List" || state["script"] != "a()" {
		t.Errorf("reverted state = %v, want view List and script a()", state)
	}
	state = applyVersionForward(state, data, dec)
	if state["view"] != "List" || state["script"] != "b()" {
		t.Errorf("forward state = %v, want view List and script b()", state)
	}
}
