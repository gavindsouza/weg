package errs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

func TestConstructors(t *testing.T) {
	cause := errors.New("disk full")
	tests := []struct {
		name string
		got  *Error
		code string
		exit int
		text string
		err  error
	}{
		{"usage", Usage(CodeUsage, "bad flag"), CodeUsage, ExitUsage, "bad flag", nil},
		{"refused", Refused(CodeNeedsPull, "pull first"), CodeNeedsPull, ExitRefused, "pull first", nil},
		{"failure", Failure(CodeFailure, "write", cause), CodeFailure, ExitFailure, "write: disk full", cause},
		{
			"cause already in the message", Failure(CodeFrappeError, "Frappe error: disk full", cause),
			CodeFrappeError, ExitFailure, "Frappe error: disk full", cause,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got.Code != tt.code || tt.got.Exit != tt.exit {
				t.Errorf("code/exit = %q/%d, want %q/%d", tt.got.Code, tt.got.Exit, tt.code, tt.exit)
			}
			if tt.got.Error() != tt.text {
				t.Errorf("Error() = %q, want %q", tt.got.Error(), tt.text)
			}
			if tt.err != nil && !errors.Is(tt.got, tt.err) {
				t.Errorf("errors.Is did not find the cause")
			}
			if tt.err == nil && tt.got.Unwrap() != nil {
				t.Errorf("Unwrap() = %v, want nil", tt.got.Unwrap())
			}
		})
	}
}

func TestWithHint(t *testing.T) {
	orig := Usage(CodeUsage, "bad")
	hinted := orig.WithHint("try --help")
	if hinted.Hint != "try --help" {
		t.Errorf("Hint = %q", hinted.Hint)
	}
	if orig.Hint != "" {
		t.Errorf("WithHint changed the original")
	}
}

func TestExitCode(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"nil", nil, ExitOK},
		{"usage", Usage(CodeUsage, "x"), ExitUsage},
		{"refused", Refused(CodeNeedsConfirmation, "x"), ExitRefused},
		{"failure", Failure(CodeFailure, "x", nil), ExitFailure},
		{"wrapped error", fmt.Errorf("ctx: %w", Refused(CodeNeedsPull, "x")), ExitRefused},
		{"canceled", context.Canceled, ExitInterrupted},
		{"wrapped canceled", fmt.Errorf("ctx: %w", context.Canceled), ExitInterrupted},
		{"plain", errors.New("boom"), ExitFailure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ExitCode(tt.err); got != tt.want {
				t.Errorf("ExitCode = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestToPayload(t *testing.T) {
	retry := Failure(CodeFailure, "network", errors.New("reset"))
	retry.Retryable = true
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"coded", Refused(CodeNeedsPull, "pull first"), `{"error":"pull first","code":"needs_pull","retryable":false}`},
		{"retryable", retry, `{"error":"network: reset","code":"failure","retryable":true}`},
		{"wrapped", fmt.Errorf("ctx: %w", Usage(CodeUsage, "bad")), `{"error":"ctx: bad","code":"usage","retryable":false}`},
		{"plain", errors.New("boom"), `{"error":"boom","code":"failure","retryable":false}`},
		{"canceled", context.Canceled, `{"error":"context canceled","code":"interrupted","retryable":false}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := json.Marshal(ToPayload(tt.err))
			if err != nil {
				t.Fatal(err)
			}
			if string(b) != tt.want {
				t.Errorf("json = %s, want %s", b, tt.want)
			}
		})
	}
}
