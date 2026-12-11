package build

import (
	"runtime/debug"
	"testing"
)

func TestUnstampedDefaults(t *testing.T) {
	if Version != "dev" || Commit != "" || Date != "" {
		t.Fatalf("got %q %q %q", Version, Commit, Date)
	}
}

func TestCurrent(t *testing.T) {
	bi := func(ver string, kv ...string) func() (*debug.BuildInfo, bool) {
		return func() (*debug.BuildInfo, bool) {
			b := &debug.BuildInfo{Main: debug.Module{Version: ver}}
			for i := 0; i < len(kv); i += 2 {
				b.Settings = append(b.Settings, debug.BuildSetting{Key: kv[i], Value: kv[i+1]})
			}
			return b, true
		}
	}
	tests := []struct {
		name    string
		stamped string
		read    func() (*debug.BuildInfo, bool)
		want    Info
	}{
		{"stamped", "v2.0.0", bi("v9"), Info{"v2.0.0", "", "", true}},
		{"go install", "dev", bi("v2.0.0"), Info{Version: "v2.0.0"}},
		{
			"devel with vcs", "dev", bi("(devel)", "vcs.revision", "abc", "vcs.time", "2026-01-02T03:04:05Z"),
			Info{"dev", "abc", "2026-01-02T03:04:05Z", false},
		},
		{
			"pseudo-version", "dev", bi("v2.0.1-0.20260102030405-abc123", "vcs.revision", "abc123"),
			Info{Version: "v2.0.1-0.20260102030405-abc123", Commit: "abc123"},
		},
		{"no build info", "dev", func() (*debug.BuildInfo, bool) { return nil, false }, Info{Version: "dev"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			oldV, oldR := Version, readBuildInfo
			t.Cleanup(func() { Version, readBuildInfo = oldV, oldR })
			Version, readBuildInfo = tc.stamped, tc.read
			if got := Current(); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
