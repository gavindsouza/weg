// Package cmdutil holds what commands share.
package cmdutil

import (
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

// Factory carries the dependencies of every command. In the GitHub CLI
// style, each command constructor takes a Factory and reads what it needs
// from it, so tests build their own Factory with fake streams and a fake
// Runner instead of reaching for process globals.
type Factory struct {
	IOStreams *iostreams.IOStreams
	Runner    run.Runner
	Profile   func(major int) (compat.Profile, error)
	Version   string
}
