/*
Copyright © 2025 Gavin <me@gavv.in>

Decoding the field values a Version records back into stored values.

Frappe's get_diff (frappe/core/doctype/version/version.py) records a changed
field's values through Document.get_formatted, which calls format_value
(frappe/utils/formatters.py), except for the fieldtypes it lists as
blacklisted (Code, Text Editor, Markdown Editor, HTML Editor). On v16 a
Link to a doctype that shows its title in links records the titles. So
how a recorded value reads back depends on the field's type (ADR 0012
decision 8, ADR 0013 decision 6).
*/

package history

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/gavindsouza/weg/internal/remote/site"
)

// fieldClass is how a replay reads a field's recorded value.
type fieldClass int

const (
	// skipField values are formatted in a way that does not read back (a
	// translated Select, a localised date or number, a Link's title): a
	// replay leaves the field as it is, and the document's last commit
	// carries its value.
	skipField fieldClass = iota
	// rawField values are recorded as stored.
	rawField
	// intField values are recorded as their digits.
	intField
	// textField values are recorded with each newline as <br>, unless they
	// hold <br, <div or <p.
	textField
)

// fieldClasses classifies the fieldtypes a replay applies; every other
// fieldtype is skipped. Code, Text Editor, Markdown Editor and HTML Editor
// are never formatted; Data, Check, JSON and a Link that shows no title
// pass through format_value unchanged.
var fieldClasses = map[string]fieldClass{
	"Code": rawField, "Text Editor": rawField, "Markdown Editor": rawField, "HTML Editor": rawField,
	"Data": rawField, "Check": rawField, "JSON": rawField, "Link": rawField,
	"Int":  intField,
	"Text": textField, "Small Text": textField, "Long Text": textField,
}

// decode reads a value recorded for a field of fieldtype back as stored. It
// reports false for a fieldtype whose values do not read back.
func decode(fieldtype string, value any) (any, bool) {
	switch fieldClasses[fieldtype] {
	case rawField:
		return value, true
	case intField:
		return decodeInt(value), true
	case textField:
		return decodeText(value), true
	case skipField:
	}
	return nil, false
}

// decodeInt turns the digits format_value records for an Int back into a
// number. Zero is never formatted and comes as a number already.
func decodeInt(value any) any {
	s, ok := value.(string)
	if !ok {
		return value
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil {
		return n
	}
	return value
}

// decodeText gives a Text, Small Text or Long Text value its newlines back.
// format_value replaces each newline with <br> unless the value holds <br,
// <div or <p, so a value with no newline and a <br> was multi-line. A one-
// line value that held a literal <br> reads as two lines; the document's
// last commit holds it as stored.
func decodeText(value any) any {
	s, ok := value.(string)
	if !ok || strings.Contains(s, "\n") || !strings.Contains(s, "<br>") {
		return value
	}
	return strings.ReplaceAll(s, "<br>", "\n")
}

// decoder reads the values a Version records for the fields of one doctype.
type decoder struct {
	ctx     context.Context
	f       *Fetcher
	doctype string // "" when the doctype is unknown: every field but name and docstatus is skipped
}

// decoderOf returns the decoder of doctype's fields for one replay.
func (f *Fetcher) decoderOf(ctx context.Context, doctype string) decoder {
	return decoder{ctx: ctx, f: f, doctype: doctype}
}

// value reads the value a Version records for field back as stored. It
// reports false when the field's value does not read back, so the replay
// leaves the field alone.
func (d decoder) value(field string, v any) (any, bool) {
	return decode(d.fieldtype(field), v)
}

// fieldtype is the type a field's values are decoded as: its type in the
// doctype's meta, or none (skipped) for a field the meta lacks, a Link
// recorded by title, or any field when the meta cannot be read. get_diff
// adds name and docstatus to the meta's fields, unformatted.
func (d decoder) fieldtype(field string) string {
	switch field {
	case "name":
		return "Data"
	case "docstatus":
		return "Int"
	}
	meta, ok := d.f.fieldTypes(d.ctx, d.doctype)
	if !ok {
		return ""
	}
	df := meta.Fields[field]
	if df.Type == "Link" && d.titleInLink(df.Options) {
		return ""
	}
	return df.Type
}

// titleInLink reports whether a Link to target may be recorded by title:
// target shows its title in links, or its meta cannot be read.
func (d decoder) titleInLink(target string) bool {
	meta, ok := d.f.fieldTypes(d.ctx, target)
	return !ok || meta.TitleInLink
}

// child is the decoder of the rows of the child table in field table.
func (d decoder) child(table string) decoder {
	child := decoder{ctx: d.ctx, f: d.f}
	if meta, ok := d.f.fieldTypes(d.ctx, d.doctype); ok {
		if df := meta.Fields[table]; df.Type == "Table" || df.Type == "Table MultiSelect" {
			child.doctype = df.Options
		}
	}
	return child
}

// fieldTypes returns doctype's meta, reading it from the site with its
// child tables' the first time it is asked for. A doctype whose meta
// cannot be read is asked for once and named in metaUnread.
func (f *Fetcher) fieldTypes(ctx context.Context, doctype string) (site.Meta, bool) {
	if doctype == "" {
		return site.Meta{}, false
	}
	if meta, ok := f.meta[doctype]; ok {
		return meta, true
	}
	if f.metaFailed[doctype] {
		return site.Meta{}, false
	}
	metas, err := f.Client.GetMeta(ctx, doctype)
	if err != nil {
		if f.metaFailed == nil {
			f.metaFailed = make(map[string]bool)
		}
		f.metaFailed[doctype] = true
		f.metaUnread = append(f.metaUnread, fmt.Sprintf("%s (%v)", doctype, err))
		return site.Meta{}, false
	}
	if f.meta == nil {
		f.meta = make(map[string]site.Meta, len(metas))
	}
	for dt, meta := range metas {
		f.meta[dt] = meta
	}
	return f.meta[doctype], true
}
