package shell

import (
	"errors"
	"reflect"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

func TestExecArgs(t *testing.T) {
	f, _, _, _ := testFactory()
	var got *ExecOptions
	cmd := NewCmdExec(f, func(o *ExecOptions) error { got = o; return nil })
	cmd.SetArgs([]string{"--site", "s", "--", "sh", "-c", "echo $0", "--site"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if got.Site != "s" || !reflect.DeepEqual(got.Argv, []string{"sh", "-c", "echo $0", "--site"}) {
		t.Fatalf("got %+v", got)
	}
}

func TestExecNeedsACommand(t *testing.T) {
	f, _, _, _ := testFactory()
	cmd := NewCmdExec(f, func(*ExecOptions) error { return nil })
	cmd.SetArgs(nil)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	if errs.ExitCode(cmd.Execute()) != 2 {
		t.Fatal("no command was not a usage error")
	}
}

func TestExecRunsInTheForegroundWithTheBenchEnvironment(t *testing.T) {
	newBench(t, twoSites)
	f, _, _, _ := testFactory()
	fake := &run.Fake{}
	fake.Register(".", "", 0)
	f.Runner = fake
	cmd := NewCmdExec(f, nil)
	cmd.SetArgs([]string{"--site", "a.localhost", "--", "echo", "hi"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	calls := fake.Calls()
	if len(calls) != 1 || !calls[0].Foreground || calls[0].Name != "echo" {
		t.Fatalf("calls: %+v", calls)
	}
	var site, root bool
	for _, kv := range calls[0].Env {
		site = site || kv == "FRAPPE_SITE=a.localhost"
		root = root || len(kv) > 18 && kv[:18] == "FRAPPE_BENCH_ROOT="
	}
	if !site || !root {
		t.Errorf("env lacks FRAPPE_SITE or FRAPPE_BENCH_ROOT: site=%v root=%v", site, root)
	}
}

func TestExecWithoutASiteRunsAnyway(t *testing.T) {
	newBench(t, twoSites)
	f, _, _, _ := testFactory()
	fake := &run.Fake{}
	fake.Register(".", "", 0)
	f.Runner = fake
	cmd := NewCmdExec(f, nil)
	cmd.SetArgs([]string{"--", "true"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, kv := range fake.Calls()[0].Env {
		if len(kv) >= 12 && kv[:12] == "FRAPPE_SITE=" {
			t.Fatalf("unexpected %s", kv)
		}
	}
}

func TestExecMissingProgram(t *testing.T) {
	newBench(t, twoSites)
	f, _, _, _ := testFactory()
	f.Runner = run.Exec{}
	cmd := NewCmdExec(f, nil)
	cmd.SetArgs([]string{"--", "weg-no-such-program"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	err := cmd.Execute()
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeNotFound || e.Message != "command not found: weg-no-such-program" {
		t.Fatalf("got %v", err)
	}
}

func TestExecWithAMissingNamedSiteRunsNothing(t *testing.T) {
	newBench(t, twoSites)
	fake, f := benchFactory("b.local")
	cmd := NewCmdExec(f, nil)
	cmd.SetArgs([]string{"--", "true"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	err := cmd.Execute()
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeSiteMissing || errs.ExitCode(err) != 2 {
		t.Fatalf("error = %v, want a site_missing usage error", err)
	}
	if n := len(fake.Calls()); n != 0 {
		t.Fatalf("%d calls ran", n)
	}
}
