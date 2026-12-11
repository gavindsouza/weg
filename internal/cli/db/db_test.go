package db

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

func testFactory() (*cmdutil.Factory, *run.Fake, *bytes.Buffer) {
	ios, _, out, _ := iostreams.Test()
	fake := &run.Fake{}
	return &cmdutil.Factory{IOStreams: ios, Runner: fake, Getenv: func(string) string { return "" }}, fake, out
}

func TestURLIsRefusedBeforeAnyLookup(t *testing.T) {
	for _, args := range [][]string{{"query", "SELECT 1", "--url", "https://x"}, {"console", "--url", "https://x"}} {
		f, fake, out := testFactory()
		t.Chdir(t.TempDir()) // no project: a lookup would fail differently
		cmd := NewCmdDB(f)
		cmd.SetArgs(args)
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		err := cmd.Execute()
		var e *errs.Error
		if !errors.As(err, &e) || e.Exit != errs.ExitUsage || !strings.Contains(e.Message, "local only") {
			t.Fatalf("%v: got %v", args, err)
		}
		if len(fake.Calls()) != 0 || out.Len() != 0 {
			t.Fatalf("%v: ran something", args)
		}
	}
}

func TestQueryFlags(t *testing.T) {
	f, _, _ := testFactory()
	var got *QueryOptions
	cmd := NewCmdQuery(f, func(o *QueryOptions) error { got = o; return nil })
	cmd.SetArgs([]string{"SELECT 1", "--write", "--site", "s", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if got.SQL != "SELECT 1" || !got.Write || got.Site != "s" || !got.Output.JSON {
		t.Fatalf("got %+v", got)
	}
}

func TestTableText(t *testing.T) {
	var buf bytes.Buffer
	rows := frappe.Rows{Columns: []string{"a", "b"}, Rows: [][]any{{"x", 2}, {nil, true}}}
	if err := (table{rows}).RenderText(&buf, false); err != nil {
		t.Fatal(err)
	}
	if want := "a\tb\nx\t2\nnull\ttrue\n"; buf.String() != want {
		t.Fatalf("got %q want %q", buf.String(), want)
	}
}

func TestWithWriteHint(t *testing.T) {
	err := withWriteHint(errs.Refused(errs.CodeReadOnly, "Frappe WegReadOnlyError: no"))
	if !strings.Contains(err.Error(), "--write") || errs.ExitCode(err) != errs.ExitRefused {
		t.Fatalf("got %v", err)
	}
	other := errs.Failure(errs.CodeFailure, "x", nil)
	if !errors.Is(withWriteHint(other), other) {
		t.Fatal("changed an unrelated error")
	}
}
