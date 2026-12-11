// Package result renders a command's result as text, JSON or the output of a
// jq query.
//
// The output contract: data goes to standard output only, the bytes of a
// format never depend on whether stdout is a terminal (only colour does), and
// the typed result a command builds is also its JSON output.
package result

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
)

// Options selects the output format. A non-empty JQ implies JSON.
type Options struct {
	JSON bool
	JQ   string
}

// TextRenderer is implemented by results that have a human-readable form.
type TextRenderer interface {
	RenderText(w io.Writer, color bool) error
}

// Write renders v to ios.Out in the format opts selects.
func Write(ios *iostreams.IOStreams, v any, opts Options) error {
	switch {
	case opts.JQ != "":
		return writeJQ(ios.Out, v, opts.JQ)
	case opts.JSON:
		b, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return errs.Failure("encode_json", "cannot encode the result as JSON", err)
		}
		return write(ios.Out, append(b, '\n'))
	}
	r, ok := v.(TextRenderer)
	if !ok {
		return errs.Failure("no_text_renderer", fmt.Sprintf("%T has no text form", v), nil)
	}
	if err := r.RenderText(ios.Out, ios.ColorEnabled()); err != nil {
		return errs.Failure("write_output", "cannot write the result", err)
	}
	return nil
}

func write(w io.Writer, b []byte) error {
	if _, err := w.Write(b); err != nil {
		return errs.Failure("write_output", "cannot write the result", err)
	}
	return nil
}
