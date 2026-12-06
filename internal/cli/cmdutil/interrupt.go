package cmdutil

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

// InterruptContext returns a context that ends on Ctrl-C or SIGTERM. The
// returned function releases the signal handler.
func InterruptContext(ctx context.Context) (context.Context, func()) {
	return signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
}
