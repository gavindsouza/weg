package output

import (
	"encoding/json"
	"io"
)

// JSON prints a value as indented JSON to the configured Writer.
// Uses 2-space indentation for readability.
func JSON(v any) error {
	return JSONTo(Writer, v)
}

// JSONTo prints a value as indented JSON to a custom writer.
func JSONTo(w io.Writer, v any) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(v)
}
