// Package version holds the version command.
package version

import (
	"io"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/result"
)

// VersionOptions holds what version runs with.
type VersionOptions struct {
	IO        *iostreams.IOStreams
	Version   string
	Commit    string
	BuildDate string

	Output result.Options
}

// VersionInfo is what version prints; its JSON form is the --json output.
// Every key is present: commit and build_date are empty when the build did
// not stamp them.
type VersionInfo struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"build_date"`
	GoVersion string `json:"go_version"`
	Platform  string `json:"platform"`
}

// RenderText writes the version as plain text. The commit and build date
// lines appear only when the build stamped them.
func (v VersionInfo) RenderText(w io.Writer, _ bool) error {
	var b strings.Builder
	b.WriteString("weg version " + v.Version + "\n")
	if v.Commit != "" {
		b.WriteString("commit: " + v.Commit + "\n")
	}
	if v.BuildDate != "" {
		b.WriteString("built: " + v.BuildDate + "\n")
	}
	b.WriteString("go: " + v.GoVersion + "\nplatform: " + v.Platform + "\n")
	_, err := io.WriteString(w, b.String())
	return err //nolint:wrapcheck // reason: result.Write wraps it as write_output
}

const versionLong = `Show the version of weg.

Output: text by default, in the same form on a terminal or not. --json
prints one object with version, commit, build_date, go_version and
platform; --jq filters it. commit and build_date are empty strings when
the build did not stamp them.

Examples:
  weg version
  weg version --json
  weg version --jq .version`

// NewCmdVersion returns the version command. runF replaces the run, for
// tests of the flags; nil prints the version.
func NewCmdVersion(f *cmdutil.Factory, runF func(*VersionOptions) error) *cobra.Command {
	opts := &VersionOptions{
		IO:        f.IOStreams,
		Version:   f.Version,
		Commit:    f.Commit,
		BuildDate: f.BuildDate,
	}
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Show version information",
		Long:  versionLong,
		Args:  cmdutil.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if runF != nil {
				return runF(opts)
			}
			asJSON := opts.Output.JSON || opts.Output.JQ != ""
			return cmdutil.JSONError(cmd, opts.IO, asJSON, runVersion(opts))
		},
	}
	fl := cmd.Flags()
	fl.BoolVar(&opts.Output.JSON, "json", false, "Print the version as JSON")
	fl.StringVar(&opts.Output.JQ, "jq", "", "Filter the JSON version with a jq expression (implies --json)")
	return cmd
}

func runVersion(o *VersionOptions) error {
	info := VersionInfo{
		Version:   o.Version,
		Commit:    o.Commit,
		BuildDate: o.BuildDate,
		GoVersion: runtime.Version(),
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
	}
	return result.Write(o.IO, info, o.Output)
}
