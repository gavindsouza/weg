package doc

import (
	"io"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
)

// dataFlag registers --data, the document fields as a JSON object.
func dataFlag(cmd *cobra.Command, data *string) {
	cmd.Flags().StringVar(data, "data", "", "Fields as a JSON object; - reads it from standard input")
}

// fields merges the --data object with the key=value pairs; a pair wins
// over the same key in --data.
func fields(data string, pairs []string, in io.Reader) (map[string]any, error) {
	out := map[string]any{}
	if data != "" {
		obj, err := cmdutil.ReadJSONObject(data, in)
		if err != nil {
			return nil, err
		}
		out = obj
	}
	kv, err := cmdutil.ParseKeyValues(pairs)
	if err != nil {
		return nil, err
	}
	for k, v := range kv {
		out[k] = v
	}
	return out, nil
}
