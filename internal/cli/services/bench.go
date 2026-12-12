// Package services holds the commands that run a bench's services: start,
// stop, restart, status and logs.
package services

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
	"github.com/gavindsouza/weg/internal/iostreams"
	svc "github.com/gavindsouza/weg/internal/services"
)

// knownServices refuses a name the bench's process list does not have.
func knownServices(benchDir string, cfg wegtoml.Config, names []string) error {
	procs := svc.Spec(benchDir, cfg).Processes
	for _, name := range names {
		if _, ok := procs[name]; !ok {
			known := slices.Sorted(maps.Keys(procs))
			return errs.Usage(errs.CodeUsage, fmt.Sprintf(
				"unknown service %q; the bench runs %s", name, strings.Join(known, ", ")))
		}
	}
	return nil
}

// progress returns where progress and notes go: standard error, or
// nowhere under -q.
func progress(ios *iostreams.IOStreams, chatter func() cmdutil.Chatter) io.Writer {
	if chatter != nil && chatter().Quiet {
		return nil
	}
	return ios.ErrOut
}

// notef writes one note to w, a writer from progress.
func notef(w io.Writer, format string, args ...any) {
	if w != nil {
		_, _ = fmt.Fprintf(w, format, args...)
	}
}
