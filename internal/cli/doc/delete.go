package doc

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe/target"
	"github.com/gavindsouza/weg/internal/result"
)

// DeleteOptions holds what doc delete runs with.
type DeleteOptions struct {
	common
	Doctype     string
	Name        string
	AllowDelete bool
}

// NewCmdDelete returns doc delete. runF replaces the run, for tests of the
// flags; nil runs the command.
func NewCmdDelete(f *cmdutil.Factory, runF func(*DeleteOptions) error) *cobra.Command {
	opts := &DeleteOptions{common: newCommon(f)}
	cmd := &cobra.Command{
		Use:   "delete <doctype> <name>",
		Short: "Delete a document",
		Long: `Delete a document.

On a terminal the command asks first. Without a terminal it refuses with
exit code 3 unless --allow-delete is given, and runs nothing.

Examples:
  weg doc delete ToDo x
  weg doc delete ToDo x --allow-delete
  weg doc delete ToDo x --allow-delete --url https://erp.example.com --json`,
		Args: cmdutil.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Doctype, opts.Name = args[0], args[1]
			if runF != nil {
				return runF(opts)
			}
			return runDelete(cmd.Context(), opts)
		},
	}
	opts.addFlags(cmd)
	cmd.Flags().BoolVar(&opts.AllowDelete, "allow-delete", false, "Delete without asking")
	return cmd
}

func runDelete(ctx context.Context, o *DeleteOptions) error {
	what := o.Doctype + " " + o.Name
	if !o.AllowDelete && !o.IO.CanPrompt() {
		// Confirm refuses off a terminal and names the flag; nothing is
		// opened first, so nothing runs.
		_, err := o.IO.Confirm("Delete "+what, false, "allow-delete")
		return err
	}
	return o.runAt(ctx, func(ctx context.Context, s target.Site, where target.Where) error {
		if err := o.confirm(what, where); err != nil {
			return err
		}
		if err := s.Delete(ctx, o.Doctype, o.Name); err != nil {
			return err
		}
		if o.Output.JSON || o.Output.JQ != "" {
			return result.Write(o.IO, deleted{Doctype: o.Doctype, Name: o.Name, Deleted: true}, o.Output)
		}
		if !o.Chatter().Quiet {
			_, _ = fmt.Fprintln(o.IO.ErrOut, "Deleted "+what)
		}
		return nil
	})
}

// confirm asks on the terminal unless --allow-delete answered already. A
// declined prompt is the same refusal as having no terminal.
func (o *DeleteOptions) confirm(what string, where target.Where) error {
	if o.AllowDelete {
		return nil
	}
	ok, err := o.IO.Confirm(fmt.Sprintf("Delete %s on %s?", what, where), false, "allow-delete")
	if err != nil {
		return err
	}
	if !ok {
		return errs.Refused(errs.CodeNeedsConfirmation, "not deleted; pass --allow-delete to delete without asking")
	}
	return nil
}

// deleted is the JSON result of doc delete.
type deleted struct {
	Doctype string `json:"doctype"`
	Name    string `json:"name"`
	Deleted bool   `json:"deleted"`
}
