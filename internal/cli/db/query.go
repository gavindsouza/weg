package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/result"
	"github.com/gavindsouza/weg/internal/run"
)

// QueryOptions holds what db query runs with.
type QueryOptions struct {
	IO     *iostreams.IOStreams
	Runner run.Runner
	Getenv func(string) string

	SQL    string
	Write  bool
	Site   string
	URL    string
	Debug  bool
	Output result.Options
}

const queryLong = `Run one SQL statement on the site's database.

The statement runs in a read-only transaction that is rolled back, so one
that writes fails with exit code 3; --write lets it run and commits it. The
SQL is the argument, or - to read it from standard input.

Output: a header row of the column names, then one tab-separated row per
result row; a value that is not a string prints as JSON. --json prints an
array of objects in column order and --jq filters it. Data goes to stdout
only; what Frappe prints goes to stderr.

Local only: --url is refused with exit code 2.

Examples:
  weg db query 'SELECT name, email FROM tabUser LIMIT 5'
  weg db query 'SELECT COUNT(*) AS n FROM tabToDo' --json
  echo 'SHOW TABLES' | weg db query -
  weg db query --write "UPDATE tabToDo SET status = 'Closed' WHERE name = 'x'"`

// NewCmdQuery returns the db query command. runF replaces the run, for
// tests of the flags; nil runs the query.
func NewCmdQuery(f *cmdutil.Factory, runF func(*QueryOptions) error) *cobra.Command {
	opts := &QueryOptions{IO: f.IOStreams, Runner: f.Runner, Getenv: f.Getenv}
	cmd := &cobra.Command{
		Use:   "query <sql|->",
		Short: "Run a SQL statement, read-only unless --write",
		Long:  queryLong,
		Args:  cmdutil.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.SQL = args[0]
			if runF != nil {
				return runF(opts)
			}
			return runQuery(cmd.Context(), opts)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&opts.Site, "site", "", "Site of the local bench (default: WEG_SITE, then the project's default site)")
	fl.BoolVar(&opts.Write, "write", false, "Allow the statement to write, and commit it")
	fl.BoolVar(&opts.Debug, "debug", false, "Show Frappe tracebacks")
	fl.StringVar(&opts.URL, "url", "", "Refused: db query is local only")
	fl.BoolVar(&opts.Output.JSON, "json", false, "Print the rows as JSON")
	fl.StringVar(&opts.Output.JQ, "jq", "", "Filter the JSON rows with a jq expression (implies --json)")
	return cmd
}

func runQuery(ctx context.Context, o *QueryOptions) error {
	if err := refuseURL("db query", o.URL); err != nil {
		return err
	}
	ctx, stop := cmdutil.InterruptContext(ctx)
	defer stop()
	sql := o.SQL
	if sql == "-" {
		b, err := io.ReadAll(o.IO.In)
		if err != nil {
			return errs.Failure(errs.CodeFailure, "read the SQL from standard input", err)
		}
		sql = string(b)
	}
	if strings.TrimSpace(sql) == "" {
		return errs.Usage(errs.CodeUsage, "no SQL to run")
	}
	bench, p, err := frappe.ResolveBench(".")
	if err != nil {
		return err
	}
	site, err := frappe.ResolveSite(p, bench, o.Site, o.Getenv)
	if err != nil {
		return err
	}
	c := &frappe.Client{
		Bench: bench, Site: site, Runner: o.Runner, Stdout: o.IO.ErrOut, Stderr: o.IO.ErrOut,
	}
	rows, err := c.Query(ctx, sql, o.Write)
	if err != nil {
		if tb := frappe.Traceback(err); tb != "" && o.Debug {
			_, _ = fmt.Fprintln(o.IO.ErrOut, tb)
		}
		return withWriteHint(err)
	}
	return result.Write(o.IO, table{rows}, o.Output)
}

// withWriteHint puts the hint of a read-only refusal into its message,
// because the root prints only the message.
func withWriteHint(err error) error {
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeReadOnly {
		return err
	}
	c := *e
	c.Message += "; pass --write to run a statement that writes"
	return &c
}

// table is the rows of a query. Its JSON form is the rows' own.
type table struct{ frappe.Rows }

// RenderText prints the column names, then each row, tab separated.
func (t table) RenderText(w io.Writer, _ bool) error {
	if len(t.Columns) == 0 {
		return nil
	}
	if err := writeLine(w, t.Columns); err != nil {
		return err
	}
	for _, row := range t.Rows.Rows {
		cells := make([]string, len(row))
		for i, v := range row {
			cells[i] = cell(v)
		}
		if err := writeLine(w, cells); err != nil {
			return err
		}
	}
	return nil
}

// cell renders one value: a string as itself, anything else as JSON.
func cell(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

func writeLine(w io.Writer, cells []string) error {
	if _, err := fmt.Fprintln(w, strings.Join(cells, "\t")); err != nil {
		return fmt.Errorf("write the rows: %w", err)
	}
	return nil
}
