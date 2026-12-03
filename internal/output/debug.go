package output

import (
	"fmt"
	"time"
)

// DebugEnabled returns true if debug output is enabled for the given category.
func DebugEnabled(category DebugCategory) bool {
	if Level < VerbosityDebug {
		return false
	}

	// If no categories specified, all are enabled
	if len(DebugCategories) == 0 {
		return true
	}

	// Check if "all" is enabled
	if DebugCategories[DebugAll] {
		return true
	}

	return DebugCategories[category]
}

// Debugf prints a formatted debug message if the category is enabled.
func Debugf(category DebugCategory, format string, args ...any) {
	if !DebugEnabled(category) {
		return
	}
	writeDebug("DEBUG", category, fmt.Sprintf(format, args...))
}

// writeDebug writes a debug/trace line to stderr.
func writeDebug(level string, category DebugCategory, message string) {
	if ShowTimestamps {
		ts := time.Now().Format("15:04:05.000")
		fmt.Fprintf(ErrWriter, "[%s %s] %s: %s\n", level, ts, category, message)
	} else {
		fmt.Fprintf(ErrWriter, "[%s] %s: %s\n", level, category, message)
	}
}

// WithTiming returns a function that, when called, logs the duration of an operation.
// Use with defer for automatic timing:
//
//	defer output.WithTiming(output.DebugConfig, "parse config")()
//
// This will print: [DEBUG 14:23:01.123] config: parse config took 5ms
func WithTiming(category DebugCategory, operation string) func() {
	if !DebugEnabled(category) {
		return func() {} // No-op if debug not enabled
	}

	start := time.Now()
	return func() {
		elapsed := time.Since(start)
		Debugf(category, "%s took %s", operation, formatDuration(elapsed))
	}
}

// formatDuration formats a duration in a human-readable way.
func formatDuration(d time.Duration) string {
	if d < time.Millisecond {
		return fmt.Sprintf("%dµs", d.Microseconds())
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.2fs", d.Seconds())
	}
	return fmt.Sprintf("%.1fm", d.Minutes())
}
