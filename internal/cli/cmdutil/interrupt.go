package cmdutil

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"

	"github.com/gavindsouza/weg/internal/errs"
)

// InterruptContext returns a context that ends on Ctrl-C or SIGTERM. The
// returned function releases the signal handler.
func InterruptContext(ctx context.Context) (context.Context, func()) {
	return signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
}

// Interrupted returns err as an interruption, which exits 130, when ctx was
// cancelled or err is a cancellation; otherwise it returns err unchanged.
// The bridge root maps only *errs.Error values by their own exit status, so
// a bare context.Canceled would otherwise exit 1.
func Interrupted(ctx context.Context, err error) error {
	if !errors.Is(ctx.Err(), context.Canceled) && !errors.Is(err, context.Canceled) {
		return err
	}
	return &errs.Error{Code: errs.CodeInterrupted, Message: "interrupted", Exit: errs.ExitInterrupted, Err: err}
}
