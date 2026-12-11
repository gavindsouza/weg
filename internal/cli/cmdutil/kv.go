package cmdutil

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
)

// ParseKeyValues turns key=value arguments into a map. A value that parses
// as JSON is used as JSON, so n=3 is a number and items=[1,2] a list; any
// other value is a string. An argument without = is a usage error.
func ParseKeyValues(pairs []string) (map[string]any, error) {
	out := make(map[string]any, len(pairs))
	for _, p := range pairs {
		key, value, ok := strings.Cut(p, "=")
		if !ok || key == "" {
			return nil, errs.Usage(errs.CodeUsage, fmt.Sprintf("invalid argument %q (expected key=value)", p))
		}
		var v any
		if err := json.Unmarshal([]byte(value), &v); err != nil {
			v = value
		}
		out[key] = v
	}
	return out, nil
}

// ReadJSONObject parses arg as a JSON object. "-" reads it from in.
func ReadJSONObject(arg string, in io.Reader) (map[string]any, error) {
	data := []byte(arg)
	if arg == "-" {
		var err error
		if data, err = io.ReadAll(in); err != nil {
			return nil, errs.Failure(errs.CodeFailure, "read the JSON from standard input", err)
		}
	}
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, errs.Usage(errs.CodeUsage, "invalid JSON object: "+err.Error())
	}
	if obj == nil {
		return nil, errs.Usage(errs.CodeUsage, "invalid JSON object: got null")
	}
	return obj, nil
}
