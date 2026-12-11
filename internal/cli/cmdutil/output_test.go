package cmdutil

import (
	"io"
	"testing"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/iostreams"
)

type outputValue struct {
	Name string `json:"name"`
}

func (v outputValue) RenderText(w io.Writer, _ bool) error {
	_, err := io.WriteString(w, "name is "+v.Name+"\n")
	return err
}

func TestOutputFlags(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "name is weg\n"},
		{[]string{"--json"}, "{\n  \"name\": \"weg\"\n}\n"},
		{[]string{"--jq", ".name"}, "weg\n"},
	} {
		var o OutputFlags
		cmd := &cobra.Command{Use: "x", RunE: func(*cobra.Command, []string) error { return nil }}
		o.Add(cmd, "result")
		cmd.SetArgs(tc.args)
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		ios, _, out, _ := iostreams.Test()
		if err := o.Write(ios, outputValue{Name: "weg"}); err != nil {
			t.Fatal(err)
		}
		if out.String() != tc.want {
			t.Errorf("%v: stdout = %q, want %q", tc.args, out.String(), tc.want)
		}
	}
	var o OutputFlags
	cmd := &cobra.Command{Use: "x"}
	o.Add(cmd, "result")
	if got := cmd.Flags().Lookup("jq").Usage; got != "Filter the JSON result with a jq expression (implies --json)" {
		t.Errorf("--jq usage = %q", got)
	}
}
