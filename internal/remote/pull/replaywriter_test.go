package pull

import (
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/remote/history"
)

// A reconstructed commit whose write or removal leaves the export is
// refused before it reaches a writer.
func TestReplayCommitOfRefusesEscapingPath(t *testing.T) {
	ok := "projects/server_script/a.json"
	for _, c := range []history.ReconstructedCommit{
		{FilePath: "../evil.json", Content: map[string]any{"a": 1}},
		{FilePath: ok, Content: map[string]any{"a": 1}, Removed: []string{".git/config"}},
		{Removed: []string{ok, "projects/../../evil.json"}},
	} {
		if rc, err := replayCommitOf(c, nil); err == nil || !strings.Contains(err.Error(), "refusing") {
			t.Errorf("replayCommitOf(%q, %q) = %+v, %v, want a refusal", c.FilePath, c.Removed, rc, err)
		}
	}
}
