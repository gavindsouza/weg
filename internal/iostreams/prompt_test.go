package iostreams

import (
	"errors"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

func terminal(input string) *IOStreams {
	s, _, _, _ := Test()
	s.In = strings.NewReader(input)
	s.SetStdinTTY(true)
	s.SetStdoutTTY(true)
	return s
}

func TestPromptsRefuseOffTerminal(t *testing.T) {
	calls := map[string]func(*IOStreams) error{
		"confirm": func(s *IOStreams) error {
			_, err := s.Confirm("deleting files needs confirmation", false, "allow-delete")
			return err
		},
		"input": func(s *IOStreams) error {
			_, err := s.Input("deleting files needs confirmation", "", "allow-delete")
			return err
		},
		"password": func(s *IOStreams) error {
			_, err := s.Password("deleting files needs confirmation", "allow-delete")
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			s, _, out, errOut := Test()
			r := strings.NewReader("y\n")
			s.In = r
			err := call(s)
			if got := errs.ExitCode(err); got != errs.ExitRefused {
				t.Fatalf("exit = %d, want %d (err %v)", got, errs.ExitRefused, err)
			}
			if !strings.Contains(err.Error(), "--allow-delete") {
				t.Errorf("message %q does not name the flag", err)
			}
			if r.Len() != 1+len("\n") {
				t.Errorf("input was read: %d bytes left", r.Len())
			}
			if out.Len() != 0 || errOut.Len() != 0 {
				t.Errorf("nothing should be written, got out=%q err=%q", out, errOut)
			}
		})
	}
}

func TestConfirmParsing(t *testing.T) {
	tests := []struct {
		name  string
		input string
		def   bool
		want  bool
		fail  bool
	}{
		{"y", "y\n", false, true, false},
		{"YES", "YES\n", false, true, false},
		{"n", "n\n", true, false, false},
		{"No", "No\n", true, false, false},
		{"empty default true", "\n", true, true, false},
		{"empty default false", "\n", false, false, false},
		{"retry then yes", "maybe\nyes\n", false, true, false},
		{"three bad answers", "a\nb\nc\ny\n", false, false, true},
		{"eof", "", false, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := terminal(tt.input)
			got, err := s.Confirm("sure?", tt.def, "yes")
			if (err != nil) != tt.fail || got != tt.want {
				t.Fatalf("got (%v, %v), want (%v, fail=%v)", got, err, tt.want, tt.fail)
			}
			if tt.name == "three bad answers" && errs.ExitCode(err) != errs.ExitUsage {
				t.Errorf("exit = %d, want usage", errs.ExitCode(err))
			}
		})
	}
}

func TestEOFIsWrapped(t *testing.T) {
	s := terminal("")
	_, err := s.Input("name?", "", "name")
	if err == nil || !strings.Contains(err.Error(), "read answer") {
		t.Fatalf("err = %v, want wrapped read error", err)
	}
	var e *errs.Error
	if errors.As(err, &e) {
		t.Errorf("EOF should not be a coded error: %v", err)
	}
}

func TestPromptGoesToErrOut(t *testing.T) {
	s, _, out, errOut := Test()
	s.In = strings.NewReader("y\n")
	s.SetStdinTTY(true)
	s.SetStdoutTTY(true)
	if _, err := s.Confirm("proceed?", false, "yes"); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Errorf("Out = %q, want empty", out)
	}
	if !strings.Contains(errOut.String(), "proceed? [y/N]") {
		t.Errorf("ErrOut = %q", errOut)
	}
}

func TestInputDefault(t *testing.T) {
	s := terminal("\n  typed \n")
	got, err := s.Input("name?", "dflt", "name")
	if err != nil || got != "dflt" {
		t.Fatalf("got (%q, %v), want default", got, err)
	}
	got, err = s.Input("name?", "dflt", "name")
	if err != nil || got != "typed" {
		t.Fatalf("got (%q, %v), want typed", got, err)
	}
}

func TestPasswordFromReader(t *testing.T) {
	s := terminal("s3cret\r\n")
	got, err := s.Password("token?", "token")
	if err != nil || got != "s3cret" {
		t.Fatalf("got (%q, %v)", got, err)
	}
}
