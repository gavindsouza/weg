package result

import (
	"encoding/json"
	"errors"
	"io"

	"github.com/itchyny/gojq"

	"github.com/gavindsouza/weg/internal/errs"
)

// writeJQ runs query over v, normalised through JSON so struct tags apply.
// A string result prints raw, anything else as compact JSON, one per line.
func writeJQ(w io.Writer, v any, query string) error {
	code, err := compile(query)
	if err != nil {
		return err
	}
	input, err := normalise(v)
	if err != nil {
		return err
	}
	iter := code.Run(input)
	for {
		out, ok := iter.Next()
		if !ok {
			return nil
		}
		if qerr, isErr := out.(error); isErr {
			return queryError(qerr)
		}
		line, err := formatLine(out)
		if err != nil {
			return err
		}
		if err := write(w, line); err != nil {
			return err
		}
	}
}

func compile(query string) (*gojq.Code, error) {
	q, err := gojq.Parse(query)
	if err != nil {
		return nil, errs.Usage("invalid_jq", "invalid --jq expression: "+err.Error())
	}
	code, err := gojq.Compile(q)
	if err != nil {
		return nil, errs.Usage("invalid_jq", "invalid --jq expression: "+err.Error())
	}
	return code, nil
}

func normalise(v any) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, errs.Failure("encode_json", "cannot encode the result as JSON", err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, errs.Failure("encode_json", "cannot encode the result as JSON", err)
	}
	return out, nil
}

// queryError maps a runtime error to a failure. A plain halt is not one.
func queryError(err error) error {
	var halt *gojq.HaltError
	if errors.As(err, &halt) && halt.Value() == nil {
		return nil
	}
	return errs.Failure("jq_failed", "--jq failed", err)
}

func formatLine(out any) ([]byte, error) {
	if s, ok := out.(string); ok {
		return []byte(s + "\n"), nil
	}
	enc, err := gojq.Marshal(out)
	if err != nil {
		return nil, errs.Failure("jq_failed", "--jq result cannot be encoded", err)
	}
	return append(enc, '\n'), nil
}
