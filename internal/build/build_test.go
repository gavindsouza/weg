package build

import "testing"

func TestUnstampedDefaults(t *testing.T) {
	if Version != "dev" || Commit != "" || Date != "" {
		t.Fatalf("got %q %q %q", Version, Commit, Date)
	}
}
