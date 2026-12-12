package selfupdate

import "testing"

func TestSemverCompare(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"2.0.0", "2.0.0", 0},
		{"v2.0.0", "2.0.0", 0},
		{"2.0.1", "2.0.0", 1},
		{"2.1.0", "2.0.9", 1},
		{"10.0.0", "9.9.9", 1},
		{"1.9.9", "2.0.0", -1},
		{"2.0.0", "2.0.0-rc.1", 1},
		{"2.0.0-rc.1", "2.0.0", -1},
		{"2.0.0-alpha", "2.0.0-alpha.1", -1},
		{"2.0.0-alpha.1", "2.0.0-alpha.beta", -1},
		{"2.0.0-alpha.beta", "2.0.0-beta", -1},
		{"2.0.0-beta.2", "2.0.0-beta.11", -1},
		{"2.0.0-beta.11", "2.0.0-rc.1", -1},
		{"0.0.1-alpha.9", "0.0.1-alpha.10", -1},
		{"0.1.0", "0.0.1-alpha.10", 1},
		{"0.0.1-alpha.10", "0.1.0", -1},
		{"0.1.0-rc.1", "0.1.0", -1},
		{"0.1.0", "0.1.0-rc.1", 1},
		{"2.0.0+build.1", "2.0.0+build.2", 0},
		{"2.0.1-snapshot+abc1234", "2.0.0", 1},
		{"2.0.1-snapshot+abc1234", "2.0.1", -1},
	} {
		a, err := parseSemver(tc.a)
		if err != nil {
			t.Fatalf("parse %q: %v", tc.a, err)
		}
		b, err := parseSemver(tc.b)
		if err != nil {
			t.Fatalf("parse %q: %v", tc.b, err)
		}
		if got := a.compare(b); got != tc.want {
			t.Errorf("compare(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
		if got := b.compare(a); got != -tc.want {
			t.Errorf("compare(%q, %q) = %d, want %d", tc.b, tc.a, got, -tc.want)
		}
	}
}

func TestParseSemverRejects(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"", "dev", "2", "2.0", "2.0.0.0", "02.0.0", "2.x.0", "2.0.0-", "2.0.0-a..b", "-1.0.0"} {
		if _, err := parseSemver(v); err == nil {
			t.Errorf("parseSemver(%q) succeeded", v)
		}
	}
}

func TestIsNewer(t *testing.T) {
	t.Parallel()
	if newer, err := isNewer("v2.1.0", "2.0.0"); err != nil || !newer {
		t.Errorf("isNewer(v2.1.0, 2.0.0) = %v, %v", newer, err)
	}
	if newer, err := isNewer("v1.0.0", "2.0.0"); err != nil || newer {
		t.Errorf("isNewer(v1.0.0, 2.0.0) = %v, %v", newer, err)
	}
	if newer, err := isNewer("v0.1.0", "0.0.1-alpha.10"); err != nil || !newer {
		t.Errorf("isNewer(v0.1.0, 0.0.1-alpha.10) = %v, %v", newer, err)
	}
	if newer, err := isNewer("v0.1.0-rc.1", "0.1.0"); err != nil || newer {
		t.Errorf("isNewer(v0.1.0-rc.1, 0.1.0) = %v, %v", newer, err)
	}
	if _, err := isNewer("v2.0.0", "dev"); err == nil {
		t.Error("isNewer with current dev succeeded")
	}
}
