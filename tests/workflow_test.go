package tests

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gavindsouza/weg/internal/config"
	"github.com/gavindsouza/weg/internal/testutil"
)

// TestDetectProjectContext_WalkUp verifies that DetectProjectContext
// finds the bench root when called from a subdirectory.
func TestDetectProjectContext_WalkUp(t *testing.T) {
	bench := testutil.NewBench(t).
		WithApp("frappe").
		Build()

	// Create a deeply nested subdirectory
	subdir := filepath.Join(bench, "apps", "frappe", "frappe", "core")
	if err := os.MkdirAll(subdir, 0755); err != nil {
		t.Fatalf("failed to create subdir: %v", err)
	}

	// DetectProjectContext from subdirectory should find the bench root
	result, err := config.DetectProjectContext(subdir)
	if err != nil {
		t.Fatalf("DetectProjectContext failed: %v", err)
	}

	if result.Context != config.ContextWegBench {
		t.Errorf("expected ContextWegBench, got %v", result.Context)
	}
	if result.Path != bench {
		t.Errorf("expected path %s, got %s", bench, result.Path)
	}
}

// TestDetectProjectContext_DirectDetection verifies that DetectProjectContext
// detects the context directly when called from the project root.
func TestDetectProjectContext_DirectDetection(t *testing.T) {
	bench := testutil.NewBench(t).Build()

	result, err := config.DetectProjectContext(bench)
	if err != nil {
		t.Fatalf("DetectProjectContext failed: %v", err)
	}

	if result.Context != config.ContextWegBench {
		t.Errorf("expected ContextWegBench, got %v", result.Context)
	}
}

// TestDetectProjectContext_FreshDir verifies that a fresh directory
// returns ContextFresh even after walk-up.
func TestDetectProjectContext_FreshDir(t *testing.T) {
	tmpDir := t.TempDir()

	result, err := config.DetectProjectContext(tmpDir)
	if err != nil {
		t.Fatalf("DetectProjectContext failed: %v", err)
	}

	if result.Context != config.ContextFresh {
		t.Errorf("expected ContextFresh, got %v", result.Context)
	}
}
