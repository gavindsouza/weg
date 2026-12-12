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
	"github.com/gavindsouza/weg/internal/project"
	svc "github.com/gavindsouza/weg/internal/services"
)

// appLayout is the refusal for an app layout project.
const appLayout = "this command manages bench layouts (weg.toml); the app layout is not supported by this weg build"

// findBench returns the bench layout project the working directory belongs
// to. The root's -C has already changed into the directory it names.
func findBench() (project.Project, error) {
	p, err := project.Find(".")
	if err != nil {
		return project.Project{}, err
	}
	if p.Layout != project.Bench {
		return project.Project{}, errs.Usage(errs.CodeUsage, appLayout)
	}
	return p, nil
}

// loadBench returns the bench project and its weg.toml. A weg.toml that
// still carries the legacy [bench] table loads, by wegtoml's one rule for
// that table.
func loadBench() (project.Project, wegtoml.Config, error) {
	p, err := findBench()
	if err != nil {
		return project.Project{}, wegtoml.Config{}, err
	}
	cfg, err := wegtoml.Load(p.Config)
	if err != nil {
		return project.Project{}, wegtoml.Config{}, err
	}
	return p, cfg, nil
}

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
