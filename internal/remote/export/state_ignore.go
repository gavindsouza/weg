package export

import (
	"fmt"
	"path/filepath"

	"github.com/gavindsouza/weg/internal/fsutil"
)

// StateIgnore is the content of .weg/.gitignore, which keeps credentials
// and machine-local state out of the export's git history. weg no longer
// writes workspace_state.json; an export made while it did may still hold
// one, which stays ignored.
const StateIgnore = `# Credentials - NEVER commit
credentials.toml

# Local state - machine-specific
last_push_commit
workspace_state.json

# Resumable version-history staging cache
tmp/
`

// WriteStateIgnore writes the .weg/.gitignore of the export at dir, which
// keeps credentials, local state and the staging cache untracked.
func WriteStateIgnore(dir string) error {
	path := filepath.Join(dir, ".weg", ".gitignore")
	if err := fsutil.AtomicWrite(path, []byte(StateIgnore), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
