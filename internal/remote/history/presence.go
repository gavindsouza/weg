/*
Copyright © 2025 Gavin <me@gavv.in>

Entity types only some sites have, such as the Flow doctypes, which first
shipped in Frappe v16.60.0 (ADR 0013), and the Password fields an export
leaves out.
*/

package history

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/gavindsouza/weg/internal/remote/site"
)

// checkPresence asks the site, once per Fetcher, which enabled entity types
// declared site.PresenceDocTypeListed it has: one DocType list call, made
// only when such a type is enabled. A type whose doctype the site does not
// list is absent: no list, Version, Deleted Document or window-end request
// names it, and nothing says so, since a site without Flow is normal. When
// the call fails the types are absent too, and the fetch records why as
// incomplete, so no file of theirs is removed.
func (f *Fetcher) checkPresence(ctx context.Context) {
	if f.presenceChecked {
		return
	}
	f.presenceChecked = true
	var doctypes []string
	for _, def := range site.Entities() {
		if def.Shipped && def.Presence == site.PresenceDocTypeListed && site.Enabled(f.Config, def.Type) {
			doctypes = append(doctypes, def.Doctype)
		}
	}
	if len(doctypes) == 0 {
		return
	}
	listed, err := f.listedDocTypes(ctx, doctypes)
	f.absent = make(map[string]bool, len(doctypes))
	for _, dt := range doctypes {
		f.absent[dt] = !listed[dt]
	}
	if err != nil {
		f.presenceErr = fmt.Errorf("could not ask the site whether it has these DocTypes: %w", err)
	}
}

// presencePage is the page the presence call asks for: more rows than
// there are such types, so one page holds every answer.
const presencePage = 100

// listedDocTypes returns which of doctypes the site's DocType list holds.
func (f *Fetcher) listedDocTypes(ctx context.Context, doctypes []string) (map[string]bool, error) {
	body, err := f.Client.GetListPage(ctx, "DocType", site.ListQuery{
		Filters: []any{[]any{"name", "in", doctypes}}, Fields: []string{"name"}, OrderBy: "name asc",
		Length: presencePage,
	})
	if err != nil {
		return nil, err
	}
	var page struct {
		Data []struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, fmt.Errorf("the DocType list is not JSON: %w", err)
	}
	listed := make(map[string]bool, len(page.Data))
	for _, row := range page.Data {
		listed[row.Name] = true
	}
	return listed, nil
}

// Present reports whether the site has def's doctype, asking it once per
// Fetcher. A type every supported Frappe version has is always present.
// When the site could not be asked the type reads absent and err says why.
func (f *Fetcher) Present(ctx context.Context, def site.EntityDef) (bool, error) {
	f.checkPresence(ctx)
	return f.present(def), f.presenceErr
}

// present reports whether the site has def's doctype, as far as the fetch
// knows: always for a type every supported Frappe version has.
func (f *Fetcher) present(def site.EntityDef) bool {
	return !f.absent[def.Doctype]
}

// markAbsent records that the site answered 404 for the list of def's
// doctype, one only some sites have: the type is absent for the rest of the
// run, so its 404 never reads as the deletion of its records.
func (f *Fetcher) markAbsent(def site.EntityDef) {
	if f.absent == nil {
		f.absent = make(map[string]bool)
	}
	f.absent[def.Doctype] = true
}

// Secrets returns the Password fields of def's documents by the site's live
// meta, as secrets names them; nil when the meta cannot be read.
func (f *Fetcher) Secrets(ctx context.Context, def site.EntityDef) site.Secrets {
	return f.secrets(ctx, def)
}

// secrets returns the Password fields of def's documents, from the site's
// live meta of its doctype and child tables, so a Password field Frappe
// adds later is left out too. The rows of a per-DocType file are documents
// of def's doctype, so their Password fields are named as fields of the
// rows under its rows key. A meta that cannot be read names no field; the
// replay reports it.
func (f *Fetcher) secrets(ctx context.Context, def site.EntityDef) site.Secrets {
	meta, ok := f.fieldTypes(ctx, def.Doctype)
	if !ok {
		return nil
	}
	secrets := site.Secrets{}
	for field, df := range meta.Fields {
		switch {
		case df.Type == "Password" && def.RowsKey != "":
			secrets[def.RowsKey+"."+field] = true
		case df.Type == "Password":
			secrets[field] = true
		case def.RowsKey == "" && (df.Type == "Table" || df.Type == "Table MultiSelect"):
			f.rowSecrets(ctx, secrets, field, df.Options)
		}
	}
	return secrets
}

// rowSecrets adds to secrets the Password fields of the rows of the child
// table field, whose doctype is child.
func (f *Fetcher) rowSecrets(ctx context.Context, secrets site.Secrets, field, child string) {
	meta, ok := f.fieldTypes(ctx, child)
	if !ok {
		return
	}
	for rowField, df := range meta.Fields {
		if df.Type == "Password" {
			secrets[field+"."+rowField] = true
		}
	}
}
