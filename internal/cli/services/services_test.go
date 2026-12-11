package services

import (
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

func startRunner(bench string) *run.Fake {
	f := &run.Fake{}
	f.Register(`^process-compose version -U -u \S+$`, fakeVersion, 0)
	sock := regexp.QuoteMeta(bench) + `/\.weg/run/pc\.sock`
	f.Register(`^process-compose up -t=false -U -u `+sock+` -f \S+ --ordered-shutdown( \w+)*$`, "", 0)
	f.Register(`^process-compose process list -o json -U -u \S+$`, fakeList, 0)
	return f
}

func TestStartPrintsNothingOnStdout(t *testing.T) {
	dir := newBench(t)
	f, out, errOut := testFactory()
	fake := startRunner(dir)
	f.Runner = fake
	if err := execute(t, NewCmdStart(f, nil)); err != nil {
		t.Fatal(err)
	}
	fake.Verify(t)
	if out.String() != "" {
		t.Errorf("stdout = %q, want nothing", out)
	}
	if !strings.Contains(errOut.String(), "running on "+dir+"/.weg/run/pc.sock") {
		t.Errorf("stderr = %q, want where the services run", errOut)
	}
}

func TestStartWithServiceNamesStartsOnlyThose(t *testing.T) {
	dir := newBench(t)
	f, _, _ := testFactory()
	fake := startRunner(dir)
	f.Runner = fake
	if err := execute(t, NewCmdStart(f, nil), "web"); err != nil {
		t.Fatal(err)
	}
	up := fake.Calls()[1].Args
	if up[len(up)-1] != "web" {
		t.Errorf("up %q does not end with the named service", up)
	}
}

func TestStartRefusesAnUnknownService(t *testing.T) {
	newBench(t)
	f, _, _ := testFactory()
	f.Runner = &run.Fake{}
	err := execute(t, NewCmdStart(f, nil), "nosuch")
	wantExit(t, err, errs.ExitUsage)
	if !strings.Contains(err.Error(), "web") {
		t.Errorf("error %q does not list the services", err)
	}
}

func TestStartWhenRunningIsANote(t *testing.T) {
	dir := newBench(t)
	listen(t, dir)
	f, out, errOut := testFactory()
	fake := &run.Fake{}
	fake.Register(`^process-compose process list -o json -U -u \S+$`, fakeList, 0)
	f.Runner = fake
	if err := execute(t, NewCmdStart(f, nil)); err != nil {
		t.Fatal(err)
	}
	if out.String() != "" || !strings.Contains(errOut.String(), "already running") {
		t.Errorf("stdout %q, stderr %q: want only an already-running note", out, errOut)
	}
}

// The app layout is a project like a bench; an older weg's bench directly
// in .weg/ is the one thing every command refuses, naming weg init.
func TestCommandsRefuseAnOldLayout(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"pyproject.toml": "[project]\nname = \"x\"\n\n[tool.weg]\n", ".weg/weg.toml": benchToml,
	})
	t.Chdir(dir)
	f, _, _ := testFactory()
	fake := &run.Fake{}
	f.Runner = fake
	for _, cmd := range []func() error{
		func() error { return execute(t, NewCmdStart(f, nil)) },
		func() error { return execute(t, NewCmdStop(f, nil)) },
		func() error { return execute(t, NewCmdRestart(f, nil)) },
		func() error { return execute(t, NewCmdStatus(f, nil)) },
		func() error { return execute(t, NewCmdLogs(f, nil)) },
	} {
		err := cmd()
		wantExit(t, err, errs.ExitUsage)
		if errs.ToPayload(err).Code != errs.CodeOldLayout || !strings.Contains(err.Error(), "Run `weg init` in") {
			t.Errorf("error %q is not the old layout error", err)
		}
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Errorf("an old layout ran %d processes", len(calls))
	}
}

func TestStopWhenNothingRunsIsANote(t *testing.T) {
	newBench(t)
	f, out, errOut := testFactory()
	fake := &run.Fake{}
	f.Runner = fake
	if err := execute(t, NewCmdStop(f, nil)); err != nil {
		t.Fatal(err)
	}
	if len(fake.Calls()) != 0 {
		t.Errorf("stop ran %d commands, want none", len(fake.Calls()))
	}
	if out.String() != "" || !strings.Contains(errOut.String(), "not running") {
		t.Errorf("stdout %q, stderr %q: want only a not-running note", out, errOut)
	}
}

func TestStopUnderQuietPrintsNothing(t *testing.T) {
	newBench(t)
	f, out, errOut := testFactory()
	f.Runner = &run.Fake{}
	f.Chatter = func() cmdutil.Chatter { return cmdutil.Chatter{Quiet: true} }
	if err := execute(t, NewCmdStop(f, nil)); err != nil {
		t.Fatal(err)
	}
	if out.String() != "" || errOut.String() != "" {
		t.Errorf("stdout %q, stderr %q: want nothing under -q", out, errOut)
	}
}

func TestStopRejectsArguments(t *testing.T) {
	newBench(t)
	f, _, _ := testFactory()
	wantExit(t, execute(t, NewCmdStop(f, nil), "web"), errs.ExitUsage)
}

func TestRestartWithNamesGoesOverTheSocket(t *testing.T) {
	dir := newBench(t)
	listen(t, dir)
	f, out, errOut := testFactory()
	fake := &run.Fake{}
	fake.Register(`^process-compose process stop web -U -u \S+$`, "", 0)
	fake.Register(`^process-compose process start web -U -u \S+$`, "", 0)
	fake.Register(`^process-compose process list -o json -U -u \S+$`, fakeList, 0)
	f.Runner = fake
	if err := execute(t, NewCmdRestart(f, nil), "web"); err != nil {
		t.Fatal(err)
	}
	fake.Verify(t)
	var subs []string
	for _, c := range fake.Calls() {
		subs = append(subs, c.Args[1])
	}
	if got := strings.Join(subs, " "); !strings.HasPrefix(got, "stop list start") {
		t.Errorf("process calls %q, want stop, then list, then start", got)
	}
	if out.String() != "" || !strings.Contains(errOut.String(), "Restarted web") {
		t.Errorf("stdout %q, stderr %q", out, errOut)
	}
}

func TestRestartWithNamesWhenNotRunningFails(t *testing.T) {
	newBench(t)
	f, _, _ := testFactory()
	f.Runner = &run.Fake{}
	err := execute(t, NewCmdRestart(f, nil), "web")
	wantExit(t, err, errs.ExitFailure)
	if !strings.Contains(err.Error(), "weg start") {
		t.Errorf("error %q does not point at weg start", err)
	}
}

func TestRestartWithoutNamesStopsThenStarts(t *testing.T) {
	dir := newBench(t)
	f, out, errOut := testFactory()
	fake := startRunner(dir)
	f.Runner = fake
	if err := execute(t, NewCmdRestart(f, nil)); err != nil {
		t.Fatal(err)
	}
	fake.Verify(t)
	got := errOut.String()
	if out.String() != "" || !strings.Contains(got, "not running") || !strings.Contains(got, "running on") {
		t.Errorf("stdout %q, stderr %q: want the stop note, then the start note", out, got)
	}
}

// noWatchRunner is startRunner for a launch with the watcher disabled: the
// disabling file comes after the generated one.
func noWatchRunner(bench string) *run.Fake {
	f := &run.Fake{}
	f.Register(`^process-compose version -U -u \S+$`, fakeVersion, 0)
	runDir := regexp.QuoteMeta(bench) + `/\.weg/run/`
	f.Register(`^process-compose up -t=false -U -u `+runDir+`pc\.sock -f `+runDir+`process-compose\.yaml -f `+
		runDir+`no-watch\.yaml --ordered-shutdown$`, "", 0)
	f.Register(`^process-compose process list -o json -U -u \S+$`, fakeList, 0)
	return f
}

// start --no-watch and restart --no-watch, the legacy flag, launch with
// the watcher disabled.
func TestNoWatchDisablesTheWatcher(t *testing.T) {
	for name, cmd := range map[string]func(*cmdutil.Factory) *cobra.Command{
		"start":   func(f *cmdutil.Factory) *cobra.Command { return NewCmdStart(f, nil) },
		"restart": func(f *cmdutil.Factory) *cobra.Command { return NewCmdRestart(f, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := newBench(t)
			f, _, _ := testFactory()
			fake := noWatchRunner(dir)
			f.Runner = fake
			if err := execute(t, cmd(f), "--no-watch"); err != nil {
				t.Fatal(err)
			}
			fake.Verify(t)
		})
	}
}
