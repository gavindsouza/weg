/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package site

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

// GetMeta reads the form loader's docs: the doctype's fields and its child
// tables', and whether a Link to each records the linked record's title.
func TestGetMeta(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/method/frappe.desk.form.load.getdoctype" || r.URL.Query().Get("doctype") != "Sales Order" {
			t.Errorf("unexpected request %s", r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"docs":[
			{"name":"Sales Order","show_title_field_in_link":1,"title_field":"customer_name","fields":[
				{"fieldname":"customer","fieldtype":"Link","options":"Customer"},
				{"fieldname":"items","fieldtype":"Table","options":"Sales Order Item"},
				{"fieldname":"section","fieldtype":"Section Break"}]},
			{"name":"Sales Order Item","show_title_field_in_link":0,"fields":[
				{"fieldname":"qty","fieldtype":"Float"}]}],
			"user_settings":"{}"}`))
	}))
	defer srv.Close()

	metas, err := NewClient(srv.URL, "k", "s").GetMeta(t.Context(), "Sales Order")
	if err != nil {
		t.Fatal(err)
	}
	so, item := metas["Sales Order"], metas["Sales Order Item"]
	if got := so.Fields["customer"]; got != (Field{Type: "Link", Options: "Customer"}) {
		t.Errorf("customer = %+v", got)
	}
	if got := so.Fields["items"]; got != (Field{Type: "Table", Options: "Sales Order Item"}) {
		t.Errorf("items = %+v", got)
	}
	if got := item.Fields["qty"]; got.Type != "Float" {
		t.Errorf("qty = %+v", got)
	}
	if !so.TitleInLink || item.TitleInLink {
		t.Errorf("TitleInLink: Sales Order %v, Sales Order Item %v", so.TitleInLink, item.TitleInLink)
	}
}

// A Link records the title only when the doctype shows it and its title
// field (title_field, else a field named title, else name) is not name.
func TestMetaTitleInLink(t *testing.T) {
	title := []struct {
		Fieldname string `json:"fieldname"`
		Fieldtype string `json:"fieldtype"`
		Options   string `json:"options"`
	}{{Fieldname: "title", Fieldtype: "Data"}}
	tests := []struct {
		name string
		doc  metaDoc
		want bool
	}{
		{"not shown", metaDoc{ShowTitleFieldInLink: float64(0), TitleField: "full_name"}, false},
		{"shown", metaDoc{ShowTitleFieldInLink: float64(1), TitleField: "full_name"}, true},
		{"shown as true", metaDoc{ShowTitleFieldInLink: true, TitleField: "full_name"}, true},
		{"title is name", metaDoc{ShowTitleFieldInLink: float64(1), TitleField: "name"}, false},
		{"no title field", metaDoc{ShowTitleFieldInLink: float64(1)}, false},
		{"a field named title", metaDoc{ShowTitleFieldInLink: float64(1), Fields: title}, true},
		{"absent", metaDoc{}, false},
	}
	for _, tt := range tests {
		if got := tt.doc.meta().TitleInLink; got != tt.want {
			t.Errorf("%s: TitleInLink = %v, want %v", tt.name, got, tt.want)
		}
	}
}

// A doctype the site does not have answers 404; an answer without the
// doctype's own meta is a site error.
func TestGetMetaFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("doctype") == "Missing" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"exc_type":"DoesNotExistError"}`))
			return
		}
		_, _ = w.Write([]byte(`{"docs":[{"name":"Other","fields":[]}]}`))
	}))
	defer srv.Close()
	client := NewClient(srv.URL, "k", "s")

	if _, err := client.GetMeta(t.Context(), "Missing"); !IsNotFound(err) {
		t.Errorf("missing doctype: %v, want a 404", err)
	}
	_, err := client.GetMeta(t.Context(), "Wanted")
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeSiteError {
		t.Errorf("answer without the doctype: %v, want a %s error", err, errs.CodeSiteError)
	}
}
