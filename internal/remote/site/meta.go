/*
Copyright © 2025 Gavin <me@gavv.in>

Doctype field meta, as Frappe's form loader serves it.
*/

package site

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"github.com/gavindsouza/weg/internal/errs"
)

// Field is a field's type and options as its doctype's meta declares them.
type Field struct{ Type, Options string }

// Meta is what a replay needs of a doctype's meta: the type of each field
// by fieldname, and whether a Version records a Link to this doctype by the
// linked record's title rather than its name.
type Meta struct {
	Fields      map[string]Field
	TitleInLink bool
}

// metaDoc is one doctype's meta in getdoctype's docs list.
type metaDoc struct {
	Name   string `json:"name"`
	Fields []struct {
		Fieldname string `json:"fieldname"`
		Fieldtype string `json:"fieldtype"`
		Options   string `json:"options"`
	} `json:"fields"`
	ShowTitleFieldInLink any    `json:"show_title_field_in_link"` // a Check: 0 or 1
	TitleField           string `json:"title_field"`
}

// GetMeta reads the meta of doctype and of its child tables, keyed by
// doctype, through frappe.desk.form.load.getdoctype, the loader Desk opens
// a form with. Its meta includes the site's Custom Fields.
func (c *Client) GetMeta(ctx context.Context, doctype string) (map[string]Meta, error) {
	endpoint := "/api/method/frappe.desk.form.load.getdoctype?" + url.Values{"doctype": {doctype}}.Encode()
	body, err := c.request(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Docs []metaDoc `json:"docs"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, errs.Failure(errs.CodeSiteError, "the site's meta of "+doctype+" is not JSON", err)
	}
	metas := make(map[string]Meta, len(resp.Docs))
	for _, d := range resp.Docs {
		if d.Name != "" {
			metas[d.Name] = d.meta()
		}
	}
	if _, ok := metas[doctype]; !ok {
		return nil, errs.Failure(errs.CodeSiteError, fmt.Sprintf("the site's answer holds no meta of %s", doctype), nil)
	}
	return metas, nil
}

// meta reads a doctype's fields and whether a Link to it shows its title:
// Frappe v16's Version diff records the title when show_title_field_in_link
// is set and the title field (title_field, else a field named title, else
// name) is not name.
func (d metaDoc) meta() Meta {
	m := Meta{Fields: make(map[string]Field, len(d.Fields))}
	for _, f := range d.Fields {
		m.Fields[f.Fieldname] = Field{Type: f.Fieldtype, Options: f.Options}
	}
	title := d.TitleField
	if _, has := m.Fields["title"]; title == "" && has {
		title = "title"
	}
	show := d.ShowTitleFieldInLink == float64(1) || d.ShowTitleFieldInLink == true
	m.TitleInLink = show && title != "" && title != "name"
	return m
}

// Secrets are the fields of an entity type's documents whose live meta
// types them Password, which an export never holds: "<field>" for a
// document's own field, "<table>.<field>" for a field of the rows in its
// child table <table>.
type Secrets map[string]bool
