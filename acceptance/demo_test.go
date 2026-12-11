package acceptance

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/gavindsouza/weg/internal/run"
)

const (
	demoScriptDir = "testdata/demo"
	demoTapeDir   = "../docs/demos"
)

var (
	demosOut  = flag.String("demos", "", "render the VHS demos and copy each GIF to this directory")
	demosText = flag.String("demos-text", "", "copy each demo's text transcript to this directory")
)

// TestDemos renders the tapes under docs/demos with vhs. Each script under
// testdata/demo seeds the fake site and the files one tape needs, then runs
// vhs on it, so a demo shows only the shims, the fake site and a temporary
// HOME. It runs only when -demos names the directory for the GIFs:
//
//	go test ./acceptance -run '^TestDemos$' -args -demos=<dir> -demos-text=<dir>
func TestDemos(t *testing.T) {
	if *demosOut == "" {
		t.Skip("renders the demos only with -demos=<dir>")
	}
	if *demosText == "" {
		t.Fatal("-demos needs -demos-text=<dir> for the text transcripts")
	}
	tapes, err := filepath.Abs(demoTapeDir)
	if err != nil {
		t.Fatal(err)
	}
	var extra []string
	for _, name := range []string{"vhs", "bash"} {
		bin, lookErr := run.LookPath(name)
		if lookErr != nil {
			t.Fatalf("the demos need %s: run them in the demos dev shell: %v", name, lookErr)
		}
		if dir := filepath.Dir(bin); !slices.Contains(extra, dir) {
			extra = append(extra, dir)
		}
	}
	files, err := filepath.Glob(filepath.Join(demoScriptDir, "*.txtar"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("no demo scripts under %s", demoScriptDir)
	}
	root := workRoot(t)
	var scripts atomic.Int32
	p := params(root, files)
	p.Setup = func(env *testscript.Env) error {
		if err := setup(env); err != nil {
			return err
		}
		site, _ := env.Values[siteKey{}].(*fakeSite)
		site.mu.Lock()
		site.everyDoctype = true
		site.mu.Unlock()
		path := append(filepath.SplitList(env.Getenv("PATH")), extra...)
		if err := checkPath(path[0], path); err != nil {
			return err
		}
		env.Setenv("PATH", strings.Join(path, string(os.PathListSeparator)))
		// The browser vhs drives puts a unix socket under TMPDIR, and
		// $WORK/.tmp is too deep for the 107 bytes a socket path may have.
		// A short directory under the work root goes when the test ends.
		tmp := filepath.Join(root, fmt.Sprintf("t%d", scripts.Add(1)))
		if err := os.Mkdir(tmp, 0o700); err != nil {
			return err
		}
		env.Setenv("TMPDIR", tmp)
		env.Setenv("DEMOS", tapes)
		env.Setenv("DEMO_OUT", *demosOut)
		env.Setenv("DEMO_TEXT", *demosText)
		return nil
	}
	testscript.Run(t, p)
}
