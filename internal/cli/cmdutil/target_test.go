package cmdutil

import (
	"testing"

	"github.com/spf13/cobra"
)

func TestTargetFlags(t *testing.T) {
	var tf TargetFlags
	cmd := &cobra.Command{Use: "x"}
	tf.AddLocal(cmd)
	tf.AddRemote(cmd)
	for _, name := range []string{"site", "user", "debug", "url", "api-key", "api-secret"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("no --%s flag", name)
		}
	}
	args := []string{"--site", "s", "--url", "u", "--api-key", "k", "--api-secret", "x", "--user", "bob", "--debug"}
	if err := cmd.ParseFlags(args); err != nil {
		t.Fatal(err)
	}
	want := TargetFlags{Site: "s", URL: "u", APIKey: "k", APISecret: "x", User: "bob", Debug: true}
	if tf != want {
		t.Errorf("got %+v, want %+v", tf, want)
	}
}
