package doc

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe/target"
	"github.com/gavindsouza/weg/internal/result"
)

// SetOptions holds what doc set runs with.
type SetOptions struct {
	common
	Doctype string
	Name    string
	Data    string
	Pairs   []string
}

// NewCmdSet returns doc set. runF replaces the run, for tests of the
// flags; nil runs the command.
func NewCmdSet(f *cmdutil.Factory, runF func(*SetOptions) error) *cobra.Command {
	opts := &SetOptions{common: newCommon(f)}
	cmd := &cobra.Command{
		Use:   "set <doctype> <name> [key=value...]",
		Short: "Change fields of a document",
		Long: `Change fields of a document and print its name.

The fields come from --data, a JSON object, and from key=value arguments,
which win over the same key in --data. A modified in the fields is the
version the change is based on: a local site's Frappe rejects a stale one,
and a remote write without one is based on the document as the site holds it
now. --json prints the whole saved document.

Examples:
  weg doc set ToDo x status=Closed
  echo '{"status":"Closed"}' | weg doc set ToDo x --data - --json
  weg doc set ToDo x status=Closed --url https://erp.example.com`,
		Args: cmdutil.MinimumArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Doctype, opts.Name, opts.Pairs = args[0], args[1], args[2:]
			if runF != nil {
				return runF(opts)
			}
			return runSet(cmd.Context(), opts)
		},
	}
	opts.addFlags(cmd)
	dataFlag(cmd, &opts.Data)
	return cmd
}

func runSet(ctx context.Context, o *SetOptions) error {
	fl, err := fields(o.Data, o.Pairs, o.IO.In)
	if err != nil {
		return err
	}
	if len(fl) == 0 {
		return errs.Usage(errs.CodeUsage, "nothing to set: give key=value arguments or --data")
	}
	return o.run(ctx, func(ctx context.Context, s target.Site) error {
		doc, err := s.Update(ctx, o.Doctype, o.Name, fl)
		if err != nil {
			return err
		}
		return result.Write(o.IO, saved(doc), o.Output)
	})
}
