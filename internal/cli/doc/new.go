package doc

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/frappe/target"
	"github.com/gavindsouza/weg/internal/result"
)

// NewOptions holds what doc new runs with.
type NewOptions struct {
	common
	Doctype string
	Data    string
	Pairs   []string
}

// NewCmdNew returns doc new. runF replaces the run, for tests of the
// flags; nil runs the command.
func NewCmdNew(f *cmdutil.Factory, runF func(*NewOptions) error) *cobra.Command {
	opts := &NewOptions{common: newCommon(f)}
	cmd := &cobra.Command{
		Use:   "new <doctype> [key=value...]",
		Short: "Create a document",
		Long: `Create a document of a doctype and print its new name.

The fields come from --data, a JSON object, and from key=value arguments,
which win over the same key in --data. A value that parses as JSON is sent
as JSON, so n=3 is a number; anything else is a string. --json prints the
whole saved document.

Examples:
  weg doc new ToDo description="Write the docs"
  echo '{"description":"x","priority":"High"}' | weg doc new ToDo --data -
  weg doc new ToDo description=x --url https://erp.example.com --json`,
		Args: cmdutil.MinimumArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Doctype, opts.Pairs = args[0], args[1:]
			if runF != nil {
				return runF(opts)
			}
			return runNew(cmd.Context(), opts)
		},
	}
	opts.addFlags(cmd)
	dataFlag(cmd, &opts.Data)
	return cmd
}

func runNew(ctx context.Context, o *NewOptions) error {
	fl, err := fields(o.Data, o.Pairs, o.IO.In)
	if err != nil {
		return err
	}
	return o.run(ctx, func(ctx context.Context, s target.Site) error {
		doc, err := s.Insert(ctx, o.Doctype, fl)
		if err != nil {
			return err
		}
		return result.Write(o.IO, saved(doc), o.Output)
	})
}

// saved is a document a write returned. Its text form is its name; its
// JSON form is the whole document.
type saved map[string]any

// RenderText prints the document's name.
func (d saved) RenderText(w io.Writer, _ bool) error {
	return writeText(w, fmt.Sprint(d["name"])+"\n")
}
