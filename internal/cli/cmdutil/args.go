package cmdutil

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/errs"
)

// ExactArgs requires exactly n arguments. A mistake is a usage error, so
// it exits 2.
func ExactArgs(n int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) != n {
			return argCountError(cmd, fmt.Sprintf("accepts %d arg(s)", n), len(args))
		}
		return nil
	}
}

// MinimumArgs requires at least n arguments.
func MinimumArgs(n int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) < n {
			return argCountError(cmd, fmt.Sprintf("requires at least %d arg(s)", n), len(args))
		}
		return nil
	}
}

// RangeArgs requires between lo and hi arguments.
func RangeArgs(lo, hi int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) < lo || len(args) > hi {
			return argCountError(cmd, fmt.Sprintf("accepts between %d and %d arg(s)", lo, hi), len(args))
		}
		return nil
	}
}

// NoArgs refuses any argument.
func NoArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return errs.Usage(errs.CodeUsage, fmt.Sprintf("unknown argument %q for %q", args[0], cmd.CommandPath()))
	}
	return nil
}

func argCountError(cmd *cobra.Command, want string, got int) error {
	return errs.Usage(errs.CodeUsage, fmt.Sprintf("%s %s, received %d", cmd.CommandPath(), want, got))
}
