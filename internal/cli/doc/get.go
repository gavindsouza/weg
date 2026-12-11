package doc

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/frappe/target"
	"github.com/gavindsouza/weg/internal/result"
)

// GetOptions holds what doc get runs with.
type GetOptions struct {
	common
	Doctype string
	Name    string
}

// NewCmdGet returns doc get. runF replaces the run, for tests of the
// flags; nil runs the command.
func NewCmdGet(f *cmdutil.Factory, runF func(*GetOptions) error) *cobra.Command {
	opts := &GetOptions{common: newCommon(f)}
	cmd := &cobra.Command{
		Use:   "get <doctype> <name>",
		Short: "Print a document as JSON",
		Long: `Print one document as indented JSON, with its child tables.

The text form and --json carry the same bytes; --jq filters them.

Examples:
  weg doc get User Administrator
  weg doc get ToDo x --jq .status
  weg doc get ToDo x --url https://erp.example.com`,
		Args: cmdutil.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Doctype, opts.Name = args[0], args[1]
			if runF != nil {
				return runF(opts)
			}
			return runGet(cmd.Context(), opts)
		},
	}
	opts.addFlags(cmd)
	return cmd
}

func runGet(ctx context.Context, o *GetOptions) error {
	return o.run(ctx, func(ctx context.Context, s target.Site) error {
		doc, err := s.Get(ctx, o.Doctype, o.Name)
		if err != nil {
			return err
		}
		return result.Write(o.IO, document(doc), o.Output)
	})
}

// document is one document. Its text form is its JSON form.
type document map[string]any

// RenderText prints the document as indented JSON.
func (d document) RenderText(w io.Writer, _ bool) error {
	b, err := json.MarshalIndent(map[string]any(d), "", "  ")
	if err != nil {
		return fmt.Errorf("encode the document: %w", err)
	}
	return writeText(w, string(b)+"\n")
}
