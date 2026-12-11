package root

import (
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/gavindsouza/weg/internal/errs"
)

// Execute runs cmd on args and returns the command that ran, with cobra's
// own command-line errors made usage errors. weg's global
// flags given ahead of the subcommand are parsed here first, so a command
// that takes its arguments unparsed, such as bench, never receives them.
// Everything from the subcommand on reaches cobra unchanged.
func Execute(cmd *cobra.Command, args []string) (*cobra.Command, error) {
	prefix, rest, err := splitGlobals(cmd.PersistentFlags(), args)
	if err != nil {
		return cmd, err
	}
	if err = cmd.PersistentFlags().Parse(prefix); err != nil {
		return cmd, errs.Usage(errs.CodeUsage, err.Error())
	}
	cmd.SetArgs(rest)
	c, err := cmd.ExecuteC()
	return c, UsageError(err)
}

// splitGlobals splits args into the leading run of flags fs knows, with
// their values, and the rest. It stops at "--", at the first word that is
// not a flag, and at the first flag fs does not know, such as -h or
// --version. rest is never nil, because cobra reads os.Args for nil.
func splitGlobals(fs *pflag.FlagSet, args []string) (prefix, rest []string, err error) {
	i := 0
	for i < len(args) {
		n, err := globalLen(fs, args[i:])
		if err != nil {
			return nil, nil, err
		}
		if n == 0 {
			break
		}
		i += n
	}
	return args[:i], append([]string{}, args[i:]...), nil
}

// globalLen returns how many words the flag at the head of args takes,
// its value included, or 0 when the head is not one of fs's flags.
func globalLen(fs *pflag.FlagSet, args []string) (int, error) {
	tok := args[0]
	switch {
	case tok == "--" || !strings.HasPrefix(tok, "-") || tok == "-":
		return 0, nil
	case strings.HasPrefix(tok, "--"):
		name, _, inline := strings.Cut(tok[2:], "=")
		fl := fs.Lookup(name)
		if fl == nil {
			return 0, nil
		}
		return valueLen(fl, tok, inline, args)
	}
	// A run of shorthands, as in -qv or -Cdir: every one but a flag that
	// takes a value must be a switch, and the value is the rest of the
	// word or the next word.
	for j, r := range tok[1:] {
		if r >= utf8.RuneSelf {
			return 0, nil
		}
		fl := fs.ShorthandLookup(string(r))
		if fl == nil {
			return 0, nil
		}
		rem := tok[2+j:]
		if fl.NoOptDefVal == "" || strings.HasPrefix(rem, "=") {
			return valueLen(fl, tok, rem != "", args)
		}
	}
	return 1, nil
}

// valueLen returns 1 when fl's value is inline in tok or fl needs none,
// and 2 when the value is the next word.
func valueLen(fl *pflag.Flag, tok string, inline bool, args []string) (int, error) {
	if inline || fl.NoOptDefVal != "" {
		return 1, nil
	}
	if len(args) < 2 {
		return 0, errs.Usage(errs.CodeUsage, "flag needs an argument: "+tok)
	}
	return 2, nil
}
