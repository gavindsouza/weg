package cmdutil

import (
	"encoding/json"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
)

// JSONError prints err in the JSON error shape on standard error when
// asJSON is set, and keeps cobra from printing it again as text. It returns
// err unchanged, so the exit status stays the same. Without asJSON, or with
// no error, it does nothing.
func JSONError(cmd *cobra.Command, ios *iostreams.IOStreams, asJSON bool, err error) error {
	if !asJSON || err == nil {
		return err
	}
	b, merr := json.MarshalIndent(errs.ToPayload(err), "", "  ")
	if merr != nil {
		return err
	}
	if _, werr := ios.ErrOut.Write(append(b, '\n')); werr != nil {
		return err
	}
	cmd.SilenceErrors = true
	return err
}
