package shell

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/frappe/target"
	"github.com/gavindsouza/weg/internal/iostreams"
)

// fakeSite answers Call and refuses every other verb.
type fakeSite struct {
	target.Site
	method string
	kwargs map[string]any
	ret    any
	err    error
}

func (f *fakeSite) Call(_ context.Context, method string, kwargs map[string]any) (any, error) {
	f.method, f.kwargs = method, kwargs
	return f.ret, f.err
}

func testFactory() (*cmdutil.Factory, *bytes.Buffer, *bytes.Buffer, *bytes.Buffer) {
	ios, in, out, errOut := iostreams.Test()
	return &cmdutil.Factory{
		IOStreams: ios, Getenv: func(string) string { return "" },
		Chatter: func() cmdutil.Chatter { return cmdutil.Chatter{} },
	}, in, out, errOut
}

// runCmd runs the call command against site, with the opener faked.
func runCmd(t *testing.T, f *cmdutil.Factory, site *fakeSite, where target.Where, args ...string) error {
	t.Helper()
	var got *CallOptions
	cmd := NewCmdCall(f, func(o *CallOptions) error {
		got = o
		return nil
	})
	cmd.SetArgs(args)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	if err := cmd.Execute(); err != nil {
		return err
	}
	got.open = func(context.Context, target.Options) (target.Site, target.Where, error) {
		return site, where, nil
	}
	return runCall(context.Background(), got)
}

func TestCallFlags(t *testing.T) {
	f, _, _, _ := testFactory()
	var got *CallOptions
	cmd := NewCmdCall(f, func(o *CallOptions) error { got = o; return nil })
	cmd.SetArgs([]string{
		"m.x", "a=1", "b=c", "--args", "{}", "--site", "s", "--url", "u", "--api-key", "k",
		"--api-secret", "z", "--user", "bob", "--debug", "--json", "--jq", ".a",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if got.Method != "m.x" || !reflect.DeepEqual(got.Pairs, []string{"a=1", "b=c"}) || got.ArgsJSON != "{}" {
		t.Errorf("method, pairs or args wrong: %+v", got)
	}
	if got.Flags.Site != "s" || got.Flags.URL != "u" || got.Flags.User != "bob" || !got.Flags.Debug ||
		!got.Output.JSON || got.Output.JQ != ".a" {
		t.Errorf("flags wrong: %+v", got)
	}
}

func TestCallNeedsMethod(t *testing.T) {
	f, _, _, _ := testFactory()
	cmd := NewCmdCall(f, func(*CallOptions) error { return nil })
	cmd.SetArgs(nil)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	if got := errs.ExitCode(cmd.Execute()); got != errs.ExitUsage {
		t.Errorf("exit code = %d, want %d", got, errs.ExitUsage)
	}
}

func TestCallText(t *testing.T) {
	tests := []struct {
		name string
		ret  any
		args []string
		want string
	}{
		{"string", "pong", nil, "pong\n"},
		{"null", nil, nil, ""},
		{"object", map[string]any{"a": 1.0}, nil, "{\n  \"a\": 1\n}\n"},
		{"json string", "pong", []string{"--json"}, "\"pong\"\n"},
		{"json null", nil, []string{"--json"}, "null\n"},
		{"jq", map[string]any{"a": 2.0}, []string{"--jq", ".a"}, "2\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, _, out, errOut := testFactory()
			site := &fakeSite{ret: tt.ret}
			args := append([]string{"frappe.ping"}, tt.args...)
			if err := runCmd(t, f, site, target.Where{Site: "s", Bench: "b"}, args...); err != nil {
				t.Fatal(err)
			}
			if out.String() != tt.want {
				t.Errorf("stdout = %q, want %q", out.String(), tt.want)
			}
			if errOut.Len() != 0 {
				t.Errorf("stderr = %q, want empty", errOut.String())
			}
		})
	}
}

func TestCallKwargs(t *testing.T) {
	f, in, _, _ := testFactory()
	in.WriteString(`{"a":"from stdin","b":2}`)
	site := &fakeSite{}
	if err := runCmd(t, f, site, target.Where{}, "m.x", "a=1", "c=x", "--args", "-"); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"a": 1.0, "b": 2.0, "c": "x"}
	if site.method != "m.x" || !reflect.DeepEqual(site.kwargs, want) {
		t.Errorf("got %s %#v, want %#v", site.method, site.kwargs, want)
	}
}

func TestCallBadPair(t *testing.T) {
	f, _, _, _ := testFactory()
	err := runCmd(t, f, &fakeSite{}, target.Where{}, "m.x", "oops")
	if got := errs.ExitCode(err); got != errs.ExitUsage {
		t.Errorf("exit code = %d, want %d (%v)", got, errs.ExitUsage, err)
	}
}

func TestCallRemoteNote(t *testing.T) {
	where := target.Where{Remote: true, URL: "https://x.example"}
	f, _, out, errOut := testFactory()
	if err := runCmd(t, f, &fakeSite{ret: "pong"}, where, "frappe.ping"); err != nil {
		t.Fatal(err)
	}
	if out.String() != "pong\n" || errOut.String() != "Using https://x.example (from --url)\n" {
		t.Errorf("stdout %q, stderr %q", out.String(), errOut.String())
	}

	f, _, _, errOut = testFactory()
	f.Chatter = func() cmdutil.Chatter { return cmdutil.Chatter{Quiet: true} }
	if err := runCmd(t, f, &fakeSite{ret: "pong"}, where, "frappe.ping"); err != nil {
		t.Fatal(err)
	}
	if errOut.Len() != 0 {
		t.Errorf("quiet stderr = %q", errOut.String())
	}
}

func TestCallDebugTraceback(t *testing.T) {
	cause := &frappe.Exception{Type: "DoesNotExistError", Message: "gone", Traceback: "TRACE"}
	fail := errs.Failure(errs.CodeNotFound, "Frappe DoesNotExistError: gone", cause)
	for _, debug := range []bool{false, true} {
		f, _, out, errOut := testFactory()
		args := []string{"m.x"}
		if debug {
			args = append(args, "--debug")
		}
		err := runCmd(t, f, &fakeSite{err: fail}, target.Where{}, args...)
		if !errors.Is(err, fail) {
			t.Fatalf("error = %v", err)
		}
		if out.Len() != 0 {
			t.Errorf("stdout = %q", out.String())
		}
		if got := strings.Contains(errOut.String(), "TRACE"); got != debug {
			t.Errorf("debug=%v: traceback shown = %v (stderr %q)", debug, got, errOut.String())
		}
	}
}
