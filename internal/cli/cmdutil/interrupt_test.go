package cmdutil

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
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

func TestInterrupted(t *testing.T) {
	live := context.Background()
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, stop := context.WithTimeout(context.Background(), 0)
	defer stop()
	<-expired.Done()
	plain := errors.New("boom")
	tests := []struct {
		name string
		ctx  context.Context
		err  error
		want int
	}{
		{"no error", live, nil, errs.ExitOK},
		{"plain error", live, plain, errs.ExitFailure},
		{"usage error", live, errs.Usage(errs.CodeUsage, "x"), errs.ExitUsage},
		{"wrapped cancellation", live, fmt.Errorf("wait: %w", context.Canceled), errs.ExitInterrupted},
		{"cancelled context", cancelled, plain, errs.ExitInterrupted},
		{"cancelled context, no error", cancelled, nil, errs.ExitInterrupted},
		{"deadline is not an interruption", expired, context.DeadlineExceeded, errs.ExitFailure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Interrupted(tt.ctx, tt.err)
			if code := errs.ExitCode(got); code != tt.want {
				t.Fatalf("exit %d, want %d (err %v)", code, tt.want, got)
			}
			if tt.want != errs.ExitInterrupted {
				if !errors.Is(got, tt.err) {
					t.Errorf("err %v changed to %v", tt.err, got)
				}
				return
			}
			var e *errs.Error
			if !errors.As(got, &e) || e.Code != errs.CodeInterrupted {
				t.Errorf("got %#v, want code %s", got, errs.CodeInterrupted)
			}
		})
	}
}
