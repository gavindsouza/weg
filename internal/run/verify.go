package run

import "testing"

// Verify fails tb for every registered stub that no call matched, so stale
// stubs do not linger in tests.
func (f *Fake) Verify(tb testing.TB) {
	tb.Helper()
	for _, pattern := range f.unused() {
		tb.Errorf("run.Fake: stub %q was registered but never called", pattern)
	}
}
