package iostreams

import (
	"os"
	"testing"
)

func TestSystem(t *testing.T) {
	s := System()
	if s == nil || s.In == nil || s.Out == nil || s.ErrOut == nil {
		t.Fatalf("System() returned incomplete streams: %+v", s)
	}
}

func TestNewSystemColor(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		tty  bool
		want bool
	}{
		{"terminal", nil, true, true},
		{"no color", map[string]string{"NO_COLOR": "1"}, true, false},
		{"dumb terminal", map[string]string{"TERM": "dumb"}, true, false},
		{"not a terminal", nil, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newSystem(func(k string) string { return tt.env[k] }, func(*os.File) bool { return tt.tty })
			if got := s.ColorEnabled(); got != tt.want {
				t.Errorf("ColorEnabled() = %v, want %v", got, tt.want)
			}
			if s.IsStdoutTTY() != tt.tty || s.IsStdinTTY() != tt.tty || s.IsStderrTTY() != tt.tty {
				t.Errorf("tty flags not taken from detector")
			}
		})
	}
}

func TestTestStreamsAndSetters(t *testing.T) {
	s, in, out, errOut := Test()
	if in == nil || out == nil || errOut == nil {
		t.Fatal("Test() returned a nil buffer")
	}
	if s.IsStdinTTY() || s.IsStdoutTTY() || s.IsStderrTTY() || s.ColorEnabled() || s.CanPrompt() {
		t.Fatal("Test() streams must start with every flag false")
	}
	s.SetStdinTTY(true)
	if s.CanPrompt() {
		t.Error("CanPrompt with stdin only")
	}
	s.SetStdoutTTY(true)
	s.SetStderrTTY(true)
	s.SetColorEnabled(true)
	if !s.CanPrompt() || !s.IsStderrTTY() || !s.ColorEnabled() {
		t.Error("setters did not take effect")
	}
}
