package toolchain

import (
	"context"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/gavindsouza/weg/internal/run"
)

// Status is what Check found for one tool.
type Status struct {
	Tool  Tool
	Found bool
	Path  string
	// Version is what the tool reported, or empty when it was not asked
	// (Nix) or did not answer.
	Version string
	// Managed is a tool weg installed: its binary lies in BinDir.
	Managed bool
	// Installable is a tool weg can install on this platform.
	Installable bool
	// Hint says how to get a tool that was not found.
	Hint string
}

// nixPaths are where the Nix installers put the nix binary, besides PATH.
// The first is under HOME and is joined to it.
var nixPaths = []string{
	filepath.Join(".nix-profile", "bin", "nix"),
	"/nix/var/nix/profiles/default/bin/nix",
}

// versionArgs are the arguments that make t print its version. Nix has
// none: weg never runs it.
func versionArgs(t Tool) []string {
	switch t {
	case Devbox:
		return []string{"version"}
	case UV:
		return []string{"--version"}
	case Nix:
	}
	return nil
}

// Check reports devbox, uv and Nix. devbox and uv are looked up on PATH,
// then in BinDir, and asked their version through r. Nix is looked up on
// PATH, then in its install locations by stat alone: it is never run.
func Check(ctx context.Context, r run.Runner, e Env) ([]Status, error) {
	bin, err := BinDir(e.Getenv)
	if err != nil {
		return nil, err
	}
	out := make([]Status, 0, len(Tools))
	for _, t := range Tools {
		var s Status
		if t == Nix {
			s = checkNix(e)
		} else {
			s = checkManaged(ctx, r, e, t, bin)
		}
		out = append(out, s)
	}
	return out, nil
}

func checkNix(e Env) Status {
	s := Status{Tool: Nix}
	candidates := []string{}
	if home := e.Getenv("HOME"); filepath.IsAbs(home) {
		candidates = append(candidates, filepath.Join(home, nixPaths[0]))
	}
	candidates = append(candidates, nixPaths[1:]...)
	if p, ok := find(e, string(Nix), candidates); ok {
		s.Found, s.Path = true, p
		return s
	}
	s.Hint = NixHint()
	return s
}

func checkManaged(ctx context.Context, r run.Runner, e Env, t Tool, bin string) Status {
	_, _, installable := pinned(t, e)
	s := Status{Tool: t, Installable: installable}
	p, ok := find(e, string(t), []string{filepath.Join(bin, string(t))})
	if !ok {
		s.Hint = missingHint(t, installable, bin)
		return s
	}
	s.Found, s.Path = true, p
	s.Managed = filepath.Dir(p) == bin
	s.Version = probeVersion(ctx, r, t, p)
	return s
}

// find looks name up on PATH, then returns the first candidate that is an
// executable regular file.
func find(e Env, name string, candidates []string) (string, bool) {
	if p, err := e.LookPath(name); err == nil {
		return p, true
	}
	for _, c := range candidates {
		info, err := e.Stat(c)
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return c, true
		}
	}
	return "", false
}

func missingHint(t Tool, installable bool, bin string) string {
	if !installable {
		return ManualHint(t)
	}
	return "weg can install " + string(t) + " " + pins[t].Version + " into " + bin + ".\n" + ManualHint(t)
}

// probeVersion asks the tool at path for its version. A tool that fails to
// answer reports no version rather than an error: it was still found.
func probeVersion(ctx context.Context, r run.Runner, t Tool, path string) string {
	out, err := r.Output(ctx, run.Cmd{Name: path, Args: versionArgs(t)})
	if err != nil {
		return ""
	}
	return parseVersion(string(out))
}

// parseVersion returns the first word of the first line that starts with a
// digit: "0.23.0" from devbox, "0.13.10" from "uv 0.13.10 (abc 2026-11-24)".
func parseVersion(out string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	for _, f := range strings.Fields(line) {
		if f != "" && unicode.IsDigit(rune(f[0])) {
			return f
		}
	}
	return ""
}
