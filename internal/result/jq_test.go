package result

import (
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
)

func runJQ(t *testing.T, v any, query string) (string, string, error) {
	t.Helper()
	ios, _, out, errOut := iostreams.Test()
	err := Write(ios, v, Options{JQ: query})
	return out.String(), errOut.String(), err
}

func TestJQ(t *testing.T) {
	type named struct {
		Name string `json:"name"`
		X    int    `json:"x"`
	}
	for _, tc := range []struct {
		name  string
		v     any
		query string
		want  string
	}{
		{"raw string", named{Name: "weg"}, ".name", "weg\n"},
		{"several lines", sample(), ".items[].name", "a\nb\n"},
		{"compact object", named{X: 3}, "{a: .x}", "{\"a\":3}\n"},
		{"number", named{X: 3}, ".x", "3\n"},
		{"null", sample(), ".empty", "null\n"},
		{"empty stream", sample(), ".items[] | select(.name == \"z\")", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, errOut, err := runJQ(t, tc.v, tc.query)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
			if errOut != "" {
				t.Errorf("stderr not empty: %q", errOut)
			}
		})
	}
}

func TestJQInvalid(t *testing.T) {
	out, errOut, err := runJQ(t, sample(), ".items[")
	if errs.ExitCode(err) != errs.ExitUsage {
		t.Fatalf("exit = %d, err = %v", errs.ExitCode(err), err)
	}
	if out != "" || errOut != "" {
		t.Errorf("wrote out=%q err=%q", out, errOut)
	}
}

func TestJQCompileError(t *testing.T) {
	_, _, err := runJQ(t, sample(), "$undefined")
	if errs.ExitCode(err) != errs.ExitUsage {
		t.Fatalf("exit = %d, err = %v", errs.ExitCode(err), err)
	}
}

func TestJQRuntimeError(t *testing.T) {
	v := map[string]string{"x": "not a number"}
	_, errOut, err := runJQ(t, v, ".x | tonumber")
	if errs.ExitCode(err) != errs.ExitFailure {
		t.Fatalf("exit = %d, err = %v", errs.ExitCode(err), err)
	}
	if errOut != "" {
		t.Errorf("stderr not empty: %q", errOut)
	}
}

func TestJQHalt(t *testing.T) {
	out, _, err := runJQ(t, sample(), ".title, halt")
	if err != nil || out != "t\n" {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestJQEncodeFailure(t *testing.T) {
	_, _, err := runJQ(t, make(chan int), ".")
	if errs.ExitCode(err) != errs.ExitFailure {
		t.Fatalf("err = %v", err)
	}
}
