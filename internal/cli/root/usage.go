package root

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/errs"
)

// cobraUsagePrefixes start the messages of the cobra errors that no hook
// on the tree can turn into an *errs.Error: an unknown command that cobra
// finds itself, and the checks of required and grouped flags.
var cobraUsagePrefixes = []string{
	"unknown command ",
	"if any flags in the group ",
	"at least one of the flags in the group ",
	"required flag(s) ",
}

// UsageError returns err as a usage error, which exits 2, when it is one
// of cobra's own command-line errors that bypass the tree's hooks. Any
// other error is returned unchanged.
func UsageError(err error) error {
	if err == nil {
		return nil
	}
	var e *errs.Error
	if errors.As(err, &e) {
		return err
	}
	msg := err.Error()
	for _, p := range cobraUsagePrefixes {
		if strings.HasPrefix(msg, p) {
			return errs.Usage(errs.CodeUsage, msg)
		}
	}
	return err
}

// applyUsageRules makes every command-line mistake on the finished tree a
// usage error: a group refuses an unknown subcommand, argument checks
// return usage errors, and so do flag parse errors.
func applyUsageRules(root *cobra.Command) {
	walk(root, func(c *cobra.Command) {
		if c.HasSubCommands() && c.Run == nil && c.RunE == nil {
			c.Args = cobra.ArbitraryArgs
			c.RunE = runGroup
		}
		if c.Args != nil {
			c.Args = usageArgs(c.Args)
		}
	})
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return errs.Usage(errs.CodeUsage, err.Error())
	})
}

// walk calls fn on c and on every command below it.
func walk(c *cobra.Command, fn func(*cobra.Command)) {
	fn(c)
	for _, sub := range c.Commands() {
		walk(sub, fn)
	}
}

// usageArgs wraps an argument check so its error is a usage error.
func usageArgs(check cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		err := check(cmd, args)
		if err == nil {
			return nil
		}
		var e *errs.Error
		if errors.As(err, &e) {
			return err
		}
		return errs.Usage(errs.CodeUsage, err.Error())
	}
}

// runGroup runs a command group: help with no arguments, and a usage error
// with cobra's suggestions for an unknown subcommand.
func runGroup(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		if err := cmd.Help(); err != nil {
			return errs.Failure(errs.CodeFailure, "cannot print help", err)
		}
		return nil
	}
	msg := fmt.Sprintf("unknown command %q for %q", args[0], cmd.CommandPath())
	if s := cmd.SuggestionsFor(args[0]); len(s) > 0 {
		msg += "\n\nDid you mean this?\n\t" + strings.Join(s, "\n\t")
	}
	return errs.Usage(errs.CodeUsage, msg)
}
