package shell

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

func pyOpts(t *testing.T, tty bool, stdin string, args ...string) (*PyOptions, error) {
	t.Helper()
	f, in, _, _ := testFactory()
	in.WriteString(stdin)
	f.IOStreams.SetStdinTTY(tty)
	var got *PyOptions
	cmd := NewCmdPy(f, func(o *PyOptions) error { got = o; return nil })
	cmd.SetArgs(args)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	if err := cmd.Execute(); err != nil {
		return nil, err
	}
	return got, nil
}

func TestPyCodeSources(t *testing.T) {
	file := filepath.Join(t.TempDir(), "s.py")
	if err := os.WriteFile(file, []byte("print(2)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name         string
		tty          bool
		stdin        string
		args         []string
		code, source string
	}{
		{"flag", true, "", []string{"-c", "print(1)"}, "print(1)", "<string>"},
		{"file", true, "", []string{file}, "print(2)\n", file},
		{"dash", true, "print(3)", []string{"-"}, "print(3)", "<stdin>"},
		{"pipe", false, "print(4)", nil, "print(4)", "<stdin>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, err := pyOpts(t, tc.tty, tc.stdin, tc.args...)
			if err != nil {
				t.Fatal(err)
			}
			code, name, err := o.source()
			if err != nil || code != tc.code || name != tc.source {
				t.Fatalf("got %q, %q, %v", code, name, err)
			}
		})
	}
}

func TestPyUsageErrors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		tty   bool
		stdin string
		args  []string
		want  string
	}{
		{"flag and file", true, "", []string{"-c", "1", "x.py"}, "not both"},
		{"terminal", true, "", nil, "no code to run"},
		{"empty pipe", false, "  \n", nil, "no code to run"},
		{"empty flag value", true, "", []string{"-c", " "}, "no code to run"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, err := pyOpts(t, tc.tty, tc.stdin, tc.args...)
			if err == nil {
				_, _, err = o.source()
			}
			var e *errs.Error
			if !errors.As(err, &e) || e.Code != errs.CodeUsage || !strings.Contains(e.Message, tc.want) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestPyTerminalHintsBenchConsole(t *testing.T) {
	o, err := pyOpts(t, true, "")
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = o.source()
	var e *errs.Error
	if !errors.As(err, &e) || e.Hint != "weg bench console" {
		t.Fatalf("got %+v", err)
	}
}

func TestPyRefusesURL(t *testing.T) {
	o, err := pyOpts(t, false, "", "--url", "https://x.test", "-c", "1")
	if err != nil {
		t.Fatal(err)
	}
	if errs.ExitCode(runPy(t.Context(), o)) != 2 {
		t.Fatal("--url was not a usage error")
	}
}
