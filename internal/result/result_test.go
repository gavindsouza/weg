package result

import (
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
)

type item struct {
	Name string   `json:"name"`
	Tags []string `json:"tags"`
}

type listing struct {
	Title string   `json:"title"`
	Items []item   `json:"items"`
	Empty []string `json:"empty"`
}

func (l listing) RenderText(w io.Writer, color bool) error {
	t := l.Title
	if color {
		t = "\x1b[1m" + t + "\x1b[0m"
	}
	_, err := fmt.Fprintln(w, t)
	return err
}

type plain struct{}

func sample() listing {
	return listing{
		Title: "t",
		Items: []item{{Name: "a", Tags: []string{"x", "y"}}, {Name: "b"}},
	}
}

func TestTextColour(t *testing.T) {
	for _, tc := range []struct {
		color bool
		want  string
	}{{false, "t\n"}, {true, "\x1b[1mt\x1b[0m\n"}} {
		ios, _, out, errOut := iostreams.Test()
		ios.SetColorEnabled(tc.color)
		if err := Write(ios, sample(), Options{}); err != nil {
			t.Fatal(err)
		}
		if out.String() != tc.want {
			t.Errorf("color=%v: got %q, want %q", tc.color, out.String(), tc.want)
		}
		if errOut.Len() != 0 {
			t.Errorf("stderr not empty: %q", errOut.String())
		}
	}
}

func TestTextNeedsRenderer(t *testing.T) {
	ios, _, out, _ := iostreams.Test()
	err := Write(ios, plain{}, Options{})
	if errs.ExitCode(err) != errs.ExitFailure || err == nil {
		t.Fatalf("err = %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("wrote %q", out.String())
	}
}

func TestJSONGolden(t *testing.T) {
	want := `{
  "title": "t",
  "items": [
    {
      "name": "a",
      "tags": [
        "x",
        "y"
      ]
    },
    {
      "name": "b",
      "tags": null
    }
  ],
  "empty": null
}
`
	ios, _, out, errOut := iostreams.Test()
	if err := Write(ios, sample(), Options{JSON: true}); err != nil {
		t.Fatal(err)
	}
	if out.String() != want {
		t.Errorf("got\n%s\nwant\n%s", out.String(), want)
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr not empty: %q", errOut.String())
	}
}

func TestJSONSameOnTerminal(t *testing.T) {
	render := func(tty bool) string {
		ios, _, out, _ := iostreams.Test()
		ios.SetStdoutTTY(tty)
		ios.SetColorEnabled(tty)
		if err := Write(ios, sample(), Options{JSON: true}); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if a, b := render(true), render(false); a != b {
		t.Errorf("tty and non-tty differ:\n%s\n%s", a, b)
	}
}

func TestJSONEncodeFailure(t *testing.T) {
	ios, _, out, _ := iostreams.Test()
	err := Write(ios, make(chan int), Options{JSON: true})
	if errs.ExitCode(err) != errs.ExitFailure {
		t.Fatalf("err = %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("wrote %q", out.String())
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestWriteFailure(t *testing.T) {
	ios, _, _, _ := iostreams.Test()
	ios.Out = failWriter{}
	for _, o := range []Options{{}, {JSON: true}, {JQ: ".title"}} {
		if err := Write(ios, sample(), o); errs.ExitCode(err) != errs.ExitFailure {
			t.Errorf("%+v: err = %v", o, err)
		}
	}
}
