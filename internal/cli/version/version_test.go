package version

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
)

func run(t *testing.T, f *cmdutil.Factory, args ...string) error {
	t.Helper()
	cmd := NewCmdVersion(f, nil)
	cmd.SetArgs(args)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	return cmd.Execute()
}

func factory(version, commit, date string) (*cmdutil.Factory, func() string, func() string) {
	ios, _, out, errOut := iostreams.Test()
	return &cmdutil.Factory{IOStreams: ios, Version: version, Commit: commit, BuildDate: date}, out.String, errOut.String
}

func TestTextWithStampedBuild(t *testing.T) {
	f, out, errOut := factory("1.2.3", "abc1234", "2026-12-01")
	if err := run(t, f); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out(), "\n"), "\n")
	if len(lines) != 5 || lines[0] != "weg version 1.2.3" || lines[1] != "commit: abc1234" ||
		lines[2] != "built: 2026-12-01" || !strings.HasPrefix(lines[3], "go: go") ||
		!strings.HasPrefix(lines[4], "platform: ") || !strings.Contains(lines[4], "/") {
		t.Fatalf("got %q", out())
	}
	if errOut() != "" {
		t.Fatalf("stderr: %q", errOut())
	}
}

func TestTextOmitsUnstampedFields(t *testing.T) {
	f, out, _ := factory("dev", "", "")
	if err := run(t, f); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out(), "commit:") || strings.Contains(out(), "built:") {
		t.Fatalf("got %q", out())
	}
	if !strings.HasPrefix(out(), "weg version dev\ngo: ") {
		t.Fatalf("got %q", out())
	}
}

func TestJSONHasEveryKey(t *testing.T) {
	f, out, _ := factory("dev", "", "")
	if err := run(t, f, "--json"); err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(out()), &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"version", "commit", "build_date", "go_version", "platform"} {
		if _, ok := got[k]; !ok {
			t.Errorf("key %s missing in %v", k, got)
		}
	}
	if got["version"] != "dev" || got["commit"] != "" || got["build_date"] != "" {
		t.Fatalf("got %v", got)
	}
}

func TestJQ(t *testing.T) {
	f, out, _ := factory("9.9.9", "", "")
	if err := run(t, f, "--jq", ".version"); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out()) != "9.9.9" {
		t.Fatalf("got %q", out())
	}
}

func TestArgumentsAreAUsageError(t *testing.T) {
	f, _, _ := factory("dev", "", "")
	if got := errs.ExitCode(run(t, f, "extra")); got != errs.ExitUsage {
		t.Fatalf("exit %d", got)
	}
}
