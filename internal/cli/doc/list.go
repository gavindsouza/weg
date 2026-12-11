package doc

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/frappe/target"
	"github.com/gavindsouza/weg/internal/result"
)

// ListOptions holds what doc list runs with.
type ListOptions struct {
	common
	Doctype string
	Filters string
	Fields  string
	Limit   int
	OrderBy string
}

// NewCmdList returns doc list. runF replaces the run, for tests of the
// flags; nil runs the command.
func NewCmdList(f *cmdutil.Factory, runF func(*ListOptions) error) *cobra.Command {
	opts := &ListOptions{common: newCommon(f)}
	cmd := &cobra.Command{
		Use:   "list <doctype>",
		Short: "List documents of a doctype",
		Long: `List the documents of a doctype that the filters select.

With only the name field, text output is one name per line. With more fields
it is a header row and one tab-separated row per document, in --fields order.
--json prints an array of objects.

Examples:
  weg doc list ToDo
  weg doc list ToDo --filters '{"status":"Open"}' --fields name,description
  echo '{"owner":"Administrator"}' | weg doc list ToDo --filters - --limit 0 --json`,
		Args: cmdutil.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Doctype = args[0]
			if runF != nil {
				return runF(opts)
			}
			return runList(cmd.Context(), opts)
		},
	}
	opts.addFlags(cmd)
	fl := cmd.Flags()
	fl.StringVar(&opts.Filters, "filters", "", "JSON object of filters; - reads it from standard input")
	fl.StringVar(&opts.Fields, "fields", "name", "Comma-separated fields to return")
	fl.IntVar(&opts.Limit, "limit", 20, "Most documents to return; 0 returns every match")
	fl.StringVar(&opts.OrderBy, "order-by", "", "Order, as in \"modified desc\"")
	return cmd
}

func runList(ctx context.Context, o *ListOptions) error {
	q, err := o.query()
	if err != nil {
		return err
	}
	return o.run(ctx, func(ctx context.Context, s target.Site) error {
		docs, err := s.List(ctx, o.Doctype, q)
		if err != nil {
			return err
		}
		if docs == nil {
			docs = []map[string]any{}
		}
		return result.Write(o.IO, listing{fields: q.Fields, docs: docs}, o.Output)
	})
}

func (o *ListOptions) query() (frappe.ListQuery, error) {
	q := frappe.ListQuery{Limit: o.Limit, OrderBy: o.OrderBy}
	if o.Limit < 0 {
		return q, errs.Usage(errs.CodeUsage, "--limit must not be negative")
	}
	for _, f := range strings.Split(o.Fields, ",") {
		if f = strings.TrimSpace(f); f != "" {
			q.Fields = append(q.Fields, f)
		}
	}
	if len(q.Fields) == 0 {
		return q, errs.Usage(errs.CodeUsage, "--fields names no field")
	}
	if o.Filters != "" {
		obj, err := cmdutil.ReadJSONObject(o.Filters, o.IO.In)
		if err != nil {
			return q, err
		}
		q.Filters = obj
	}
	return q, nil
}

// listing is the documents of a list. Its JSON form is the array of
// documents; its text form follows the fields.
type listing struct {
	fields []string
	docs   []map[string]any
}

func (l listing) MarshalJSON() ([]byte, error) {
	b, err := json.Marshal(l.docs)
	if err != nil {
		return nil, fmt.Errorf("encode the documents: %w", err)
	}
	return b, nil
}

// RenderText prints one name per line for the name field alone, otherwise
// a header row and tab-separated rows.
func (l listing) RenderText(w io.Writer, _ bool) error {
	var sb strings.Builder
	if len(l.fields) != 1 || l.fields[0] != "name" {
		sb.WriteString(strings.Join(l.fields, "\t") + "\n")
	}
	for _, d := range l.docs {
		cells := make([]string, len(l.fields))
		for i, f := range l.fields {
			cells[i] = cell(d[f])
		}
		sb.WriteString(strings.Join(cells, "\t") + "\n")
	}
	return writeText(w, sb.String())
}

// cell renders a value for a table: a string as itself, null as empty and
// anything else as compact JSON. Tabs and newlines inside a string become
// spaces so a row stays one line.
func cell(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(x)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}
