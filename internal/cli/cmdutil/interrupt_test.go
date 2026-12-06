package cmdutil

import (
	"context"
	"testing"
)

func TestInterruptContext(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	ctx, stop := InterruptContext(parent)
	defer stop()
	if ctx.Err() != nil {
		t.Fatal("context ended early")
	}
	cancel()
	<-ctx.Done()
	stop()
}
