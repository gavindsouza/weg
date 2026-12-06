package remote

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

// testFactory returns a Factory over test streams and the environment env,
// with the default chatter, and the streams' stdout and stderr.
func testFactory(getenv func(string) string) (*cmdutil.Factory, *bytes.Buffer, *bytes.Buffer) {
	ios, _, out, errOut := iostreams.Test()
	return &cmdutil.Factory{
		IOStreams: ios,
		Runner:    run.Exec{},
		Getenv:    getenv,
		Chatter:   func() cmdutil.Chatter { return cmdutil.Chatter{} },
	}, out, errOut
}

func envOf(env map[string]string) func(string) string {
	return func(k string) string { return env[k] }
}

// execute runs cmd with args and returns its error.
func execute(t *testing.T, cmd *cobra.Command, args ...string) error {
	t.Helper()
	cmd.SetArgs(args)
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SilenceUsage = true
	return cmd.ExecuteContext(t.Context())
}

// The group holds the commands built so far, and none of them sets a
// PersistentPreRunE, which would stop the root's from running.
func TestNewCmdRemote(t *testing.T) {
	t.Parallel()
	f, _, _ := testFactory(envOf(nil))
	cmd := NewCmdRemote(f)
	if cmd.Use != "remote" || cmd.Short != "Work with remote Frappe sites" {
		t.Errorf("group = %q, %q", cmd.Use, cmd.Short)
	}
	var names []string
	for _, c := range append([]*cobra.Command{cmd}, cmd.Commands()...) {
		names = append(names, c.Name())
		if c.PersistentPreRunE != nil || c.PersistentPreRun != nil {
			t.Errorf("%s sets a persistent pre-run", c.Name())
		}
	}
	want := []string{"remote", "clone", "login", "logout", "pull", "push", "status", "sync"}
	if !slices.Equal(names, want) {
		t.Errorf("commands %q, want %q", names, want)
	}
	for _, banned := range []string{"AI assistance", "weg sync -m"} {
		if strings.Contains(cmd.Long, banned) {
			t.Errorf("the group's help still mentions %q", banned)
		}
	}
}

func TestNewCmdCloneParsesFlags(t *testing.T) {
	t.Parallel()
	f, _, _ := testFactory(envOf(nil))
	var got *CloneOptions
	cmd := NewCmdClone(f, func(o *CloneOptions) error { got = o; return nil })
	err := execute(t, cmd, "https://erp.example.com", "acme",
		"--api-key=k", "--api-secret", "s", "--modules=Custom,Selling", "--exclude", "report,workflow",
		"--non-interactive", "--no-history")
	if err != nil {
		t.Fatal(err)
	}
	want := CloneOptions{
		Args: []string{"https://erp.example.com", "acme"}, APIKey: "k", APISecret: "s",
		Modules: "Custom,Selling", Exclude: "report,workflow", NonInteractive: true, NoHistory: true,
	}
	if !slices.Equal(got.Args, want.Args) || got.APIKey != want.APIKey || got.APISecret != want.APISecret ||
		got.Modules != want.Modules || got.Exclude != want.Exclude ||
		got.NonInteractive != want.NonInteractive || got.NoHistory != want.NoHistory {
		t.Errorf("options %+v, want %+v", *got, want)
	}
	if got.IO != f.IOStreams || got.Runner != f.Runner || got.Getenv == nil || got.Chatter == nil {
		t.Errorf("options do not carry the Factory's streams, runner, environment and chatter: %+v", *got)
	}
}

func TestNewCmdCloneDefaultsAndArgs(t *testing.T) {
	t.Parallel()
	f, _, _ := testFactory(envOf(nil))
	var got *CloneOptions
	runF := func(o *CloneOptions) error { got = o; return nil }
	if err := execute(t, NewCmdClone(f, runF), "erp.example.com"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Args, []string{"erp.example.com"}) || got.APIKey != "" || got.Exclude != "" ||
		got.NonInteractive || got.NoHistory {
		t.Errorf("options %+v, want the URL and no flags", *got)
	}
	for _, args := range [][]string{{}, {"a", "b", "c"}} {
		got = nil
		if err := execute(t, NewCmdClone(f, runF), args...); err == nil || got != nil {
			t.Errorf("clone %q ran; want an argument error", args)
		}
	}
}

func TestNewCmdPullParsesFlags(t *testing.T) {
	t.Parallel()
	f, _, _ := testFactory(envOf(nil))
	var got *PullOptions
	runF := func(o *PullOptions) error { got = o; return nil }
	if err := execute(t, NewCmdPull(f, runF), "--dry-run", "-m", "Update scripts", "--no-history"); err != nil {
		t.Fatal(err)
	}
	if !got.DryRun || got.Message != "Update scripts" || !got.NoHistory {
		t.Errorf("options %+v, want every flag set", *got)
	}
	if got.IO != f.IOStreams || got.Runner != f.Runner || got.Getenv == nil || got.Chatter == nil {
		t.Errorf("options do not carry the Factory's streams, runner, environment and chatter: %+v", *got)
	}
	if err := execute(t, NewCmdPull(f, runF), "--message=snap"); err != nil || got.Message != "snap" || got.DryRun {
		t.Errorf("pull --message=snap: %+v, %v", *got, err)
	}
}

// --exclude completes the entity types weg exports, one comma-separated
// item at a time, never offering one already listed.
func TestCloneCompletesExclude(t *testing.T) {
	t.Parallel()
	got, dir := completeEntityTypes(nil, nil, "")
	if dir != cobra.ShellCompDirectiveNoFileComp|cobra.ShellCompDirectiveNoSpace {
		t.Errorf("directive %v", dir)
	}
	if !slices.Contains(got, "server_script\tServer Scripts") || !slices.Contains(got, "flow_agent\tFlow Agents") {
		t.Errorf("completions %q, want the shipped types with their labels", got)
	}
	got, _ = completeEntityTypes(nil, nil, "server_script,re")
	for _, c := range got {
		if !strings.HasPrefix(c, "server_script,") || strings.HasPrefix(c, "server_script,server_script") {
			t.Errorf("completion %q, want the listed type kept as the prefix and not offered again", c)
		}
	}
	if !slices.Contains(got, "server_script,report\tReports") {
		t.Errorf("completions %q, want server_script,report", got)
	}
}
