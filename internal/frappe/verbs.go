package frappe

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/gavindsouza/weg/internal/errs"
)

// The data verbs run on the site as c.User and commit when they succeed.
// Whatever Frappe or an app prints while they run goes to c.Stdout, which a
// command that prints data sets to its stderr.

// ListQuery selects documents for List. Filters is anything Frappe's
// get_list takes as filters: a field-to-value object or a list of
// conditions. Empty Fields means name only; zero Limit means every match.
type ListQuery struct {
	Filters any
	Fields  []string
	Limit   int
	OrderBy string
}

// Rows is the result of Query: the column names in the query's order and
// one value per column in each row.
type Rows struct {
	Columns []string
	Rows    [][]any
}

// MarshalJSON writes the rows as an array of objects whose keys follow the
// query's column order.
func (r Rows) MarshalJSON() ([]byte, error) {
	keys := make([][]byte, len(r.Columns))
	for i, column := range r.Columns {
		key, err := json.Marshal(column)
		if err != nil {
			return nil, fmt.Errorf("encode column %q: %w", column, err)
		}
		keys[i] = key
	}
	var buf bytes.Buffer
	buf.WriteByte('[')
	for i, row := range r.Rows {
		if i > 0 {
			buf.WriteByte(',')
		}
		if err := writeRow(&buf, keys, row); err != nil {
			return nil, err
		}
	}
	buf.WriteByte(']')
	return buf.Bytes(), nil
}

// writeRow writes one row as an object; a value missing from a short row
// is null.
func writeRow(buf *bytes.Buffer, keys [][]byte, row []any) error {
	buf.WriteByte('{')
	for i, key := range keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		var value any
		if i < len(row) {
			value = row[i]
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return fmt.Errorf("encode the value of column %s: %w", key, err)
		}
		buf.Write(key)
		buf.WriteByte(':')
		buf.Write(encoded)
	}
	buf.WriteByte('}')
	return nil
}

// Get returns the document after checking that c.User may read it.
func (c *Client) Get(ctx context.Context, doctype, name string) (map[string]any, error) {
	var doc map[string]any
	err := c.call(ctx, "get", docArgs{Doctype: doctype, Name: name}, &doc)
	return doc, err
}

// List returns the documents of doctype that q selects, with the
// permissions of c.User applied.
func (c *Client) List(ctx context.Context, doctype string, q ListQuery) ([]map[string]any, error) {
	var docs []map[string]any
	err := c.call(ctx, "list", listArgs{
		Doctype: doctype, Filters: q.Filters, Fields: q.Fields, Limit: q.Limit, OrderBy: q.OrderBy,
	}, &docs)
	return docs, err
}

// Insert creates a document of doctype from doc and returns it as saved.
func (c *Client) Insert(ctx context.Context, doctype string, doc map[string]any) (map[string]any, error) {
	var saved map[string]any
	err := c.call(ctx, "insert", insertArgs{Doctype: doctype, Doc: doc}, &saved)
	return saved, err
}

// Update applies patch to the document and saves it. A modified in patch
// is the version the change is based on: a stale one fails with
// errs.CodeSiteChanged.
func (c *Client) Update(ctx context.Context, doctype, name string, patch map[string]any) (map[string]any, error) {
	var saved map[string]any
	err := c.call(ctx, "update", updateArgs{Doctype: doctype, Name: name, Patch: patch}, &saved)
	return saved, err
}

// Delete deletes the document.
func (c *Client) Delete(ctx context.Context, doctype, name string) error {
	return c.call(ctx, "delete", docArgs{Doctype: doctype, Name: name}, nil)
}

// Call runs a whitelisted method with kwargs, as a REST call to
// /api/method would, and returns what it returned.
func (c *Client) Call(ctx context.Context, method string, kwargs map[string]any) (any, error) {
	var result any
	err := c.call(ctx, "call", callArgs{Method: method, Kwargs: kwargs}, &result)
	return result, err
}

// Query runs one SQL statement. Without write the statement must read
// only, and it runs in a read-only transaction that is rolled back; a
// statement that writes fails with errs.CodeReadOnly.
func (c *Client) Query(ctx context.Context, sql string, write bool) (Rows, error) {
	var res struct {
		Columns []string `json:"columns"`
		Rows    [][]any  `json:"rows"`
	}
	if err := c.call(ctx, "query", queryArgs{SQL: sql, Write: write}, &res); err != nil {
		return Rows{}, err
	}
	return Rows{Columns: res.Columns, Rows: res.Rows}, nil
}

// call runs verb with args and decodes the reply's data into out, keeping
// numbers as json.Number so large integers survive. A nil out ignores the
// data.
func (c *Client) call(ctx context.Context, verb string, args, out any) error {
	data, err := c.do(ctx, verb, args)
	if err != nil || out == nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(out); err != nil {
		return errs.Failure(errs.CodeFailure, "decode the helper's "+verb+" reply", err)
	}
	return nil
}

type docArgs struct {
	Doctype string `json:"doctype"`
	Name    string `json:"name"`
}

type listArgs struct {
	Doctype string   `json:"doctype"`
	Filters any      `json:"filters"`
	Fields  []string `json:"fields"`
	Limit   int      `json:"limit"`
	OrderBy string   `json:"order_by"`
}

type insertArgs struct {
	Doctype string         `json:"doctype"`
	Doc     map[string]any `json:"doc"`
}

type updateArgs struct {
	Doctype string         `json:"doctype"`
	Name    string         `json:"name"`
	Patch   map[string]any `json:"patch"`
}

type callArgs struct {
	Method string         `json:"method"`
	Kwargs map[string]any `json:"kwargs"`
}

type queryArgs struct {
	SQL   string `json:"sql"`
	Write bool   `json:"write"`
}
