package cmdutil

import (
	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/result"
)

// OutputFlags are the --json and --jq flags of a command that prints one
// result, and the writing of that result.
type OutputFlags struct {
	JSON bool
	JQ   string
}

// Add adds --json and --jq to cmd; what names the result in their help,
// such as "result".
func (o *OutputFlags) Add(cmd *cobra.Command, what string) {
	fl := cmd.Flags()
	fl.BoolVar(&o.JSON, "json", false, "Print the "+what+" as JSON")
	fl.StringVar(&o.JQ, "jq", "", "Filter the JSON "+what+" with a jq expression (implies --json)")
}

// Write writes v to standard output as text, as JSON, or through the jq
// filter, as the flags ask.
func (o *OutputFlags) Write(ios *iostreams.IOStreams, v any) error {
	return result.Write(ios, v, result.Options{JSON: o.JSON, JQ: o.JQ})
}
