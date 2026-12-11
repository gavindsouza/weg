package project

import (
	"context"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/toolchain"
)

// checkTools checks Nix, devbox and uv before anything is written. It
// refuses without Nix, which weg never installs. It returns the tools weg
// is to install, after the user agreed on a terminal or gave --yes, and
// refuses otherwise, naming where weg would put them and the commands that
// install them by hand. yes is --yes.
func (o *setup) checkTools(ctx context.Context, yes bool) ([]toolchain.Tool, error) {
	statuses, err := toolchain.Check(ctx, o.Runner, o.toolEnv)
	if err != nil {
		return nil, err
	}
	var missing []toolchain.Status
	for _, s := range statuses {
		switch {
		case s.Found:
		case s.Tool == toolchain.Nix:
			return nil, errs.Refused(errs.CodeMissingTool,
				"the environment needs Nix, which is not installed; nothing was written.\n"+s.Hint+
					"\nOr rerun with --no-sync to write the files without building the environment.")
		case !s.Installable:
			return nil, errs.Refused(errs.CodeMissingTool,
				"the environment needs "+string(s.Tool)+", which is not installed; nothing was written.\n"+s.Hint)
		default:
			missing = append(missing, s)
		}
	}
	if len(missing) == 0 || yes {
		return tools(missing), nil
	}
	bin, err := toolchain.BinDir(o.toolEnv.Getenv)
	if err != nil {
		return nil, err
	}
	list := strings.Join(names(missing), " and ")
	if o.IO.CanPrompt() {
		ok, err := o.IO.Confirm("Install "+list+" into "+bin+"?", true, "yes")
		if err != nil {
			return nil, err
		}
		if ok {
			return tools(missing), nil
		}
	}
	verb, hints := "is", make([]string, len(missing))
	if len(missing) > 1 {
		verb = "are"
	}
	for i, s := range missing {
		hints[i] = s.Hint
	}
	return nil, errs.Refused(errs.CodeMissingTool,
		"the environment needs "+list+", which "+verb+" not installed; nothing was written.\n"+
			strings.Join(hints, "\n")+
			"\nRerun with --yes to let weg install them, or with --no-sync to write the files only.")
}

// installTools installs each tool into weg's tool directory and puts that
// directory first on PATH, so the reconcile finds them.
func (o *setup) installTools(ctx context.Context, missing []toolchain.Tool) error {
	if len(missing) == 0 {
		return nil
	}
	w := progress(o.IO, o.Chatter)
	for _, t := range missing {
		if _, err := toolchain.Install(ctx, o.toolEnv, t, w); err != nil {
			return err
		}
	}
	return toolchain.PrependPath(o.toolEnv.Getenv, o.setenv)
}

func tools(list []toolchain.Status) []toolchain.Tool {
	out := make([]toolchain.Tool, len(list))
	for i, s := range list {
		out[i] = s.Tool
	}
	return out
}

func names(list []toolchain.Status) []string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = string(s.Tool)
	}
	return out
}
