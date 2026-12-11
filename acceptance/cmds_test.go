package acceptance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/gavindsouza/weg/internal/run"
)

// exitsTimeout bounds one exits command, so a legacy command that blocks
// (on a prompt, a lock or a dead network) fails the script quickly.
const exitsTimeout = 20 * time.Second

// siteKey is the testscript Value under which Setup stores the fake site.
type siteKey struct{}

func commands() map[string]func(ts *testscript.TestScript, neg bool, args []string) {
	return map[string]func(ts *testscript.TestScript, neg bool, args []string){
		"exits":         cmdExits,
		"perm":          cmdPerm,
		"replace":       cmdReplace,
		"site-seed":     cmdSiteSeed,
		"site-set":      cmdSiteSet,
		"site-get":      cmdSiteGet,
		"site-requests": cmdSiteRequests,
		"stdout-json":   cmdStdoutJSON,
		"stderr-error":  cmdStderrError,
	}
}

func site(ts *testscript.TestScript) *fakeSite {
	s, ok := ts.Value(siteKey{}).(*fakeSite)
	if !ok {
		ts.Fatalf("no fake site in this script")
	}
	return s
}

func usage(ts *testscript.TestScript, neg bool, args []string, n int, form string) {
	if neg {
		ts.Fatalf("unsupported: ! %s", form)
	}
	if len(args) != n {
		ts.Fatalf("usage: %s", form)
	}
}

// cmdExits runs a program and fails unless it exits with the given code:
//
//	exits <code> <prog> [args...]
//
// The program gets the script's environment and directory and no standard
// input; its output becomes stdout and stderr for the commands that follow.
func cmdExits(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) < 2 {
		ts.Fatalf("usage: exits <code> <prog> [args...]")
	}
	want, err := strconv.Atoi(args[0])
	ts.Check(err)
	env := scriptEnv(ts)
	prog, err := lookPath(args[1], env)
	ts.Check(err)

	ctx, cancel := context.WithTimeout(context.Background(), exitsTimeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	err = run.Exec{}.Run(ctx, run.Cmd{
		Name: prog, Args: args[2:], Dir: ts.MkAbs("."), Env: env,
		Stdout: &stdout, Stderr: &stderr,
	})
	_, _ = ts.Stdout().Write(stdout.Bytes())
	_, _ = ts.Stderr().Write(stderr.Bytes())

	got := 0
	var exit *run.ExitError
	switch {
	case err == nil:
	case errors.Is(err, context.DeadlineExceeded):
		ts.Fatalf("%s did not finish within %s", args[1], exitsTimeout)
	case errors.As(err, &exit):
		got = exit.Code
	default:
		ts.Fatalf("%s: %v", args[1], err)
	}
	if got != want {
		ts.Fatalf("%s exited %d, want %d", args[1], got, want)
	}
}

// scriptEnv returns the script's current environment. testscript does not
// expose it, so it is read back by running env from the script's PATH,
// into a file so the dump stays out of the script's log.
func scriptEnv(ts *testscript.TestScript) []string {
	dump := filepath.Join(ts.Getenv("TMPDIR"), "exits-env")
	ts.Check(ts.Exec("sh", "-c", `exec env -0 >"$0"`, dump))
	var env []string
	for kv := range strings.SplitSeq(ts.ReadFile(dump), "\x00") {
		if kv != "" {
			env = append(env, kv)
		}
	}
	return env
}

// lookPath finds name in the PATH of env.
func lookPath(name string, env []string) (string, error) {
	if strings.ContainsRune(name, '/') {
		return name, nil
	}
	for _, kv := range env {
		if p, ok := strings.CutPrefix(kv, "PATH="); ok {
			if dir, found := findInPath(name, p); found {
				return filepath.Join(dir, name), nil
			}
		}
	}
	return "", fmt.Errorf("%s not found in the script's PATH", name)
}

// cmdPerm fails unless file has exactly the given permission bits:
//
//	perm <octal> <file>
func cmdPerm(ts *testscript.TestScript, neg bool, args []string) {
	usage(ts, neg, args, 2, "perm <octal> <file>")
	want, err := strconv.ParseUint(args[0], 8, 32)
	ts.Check(err)
	info, err := os.Stat(ts.MkAbs(args[1]))
	ts.Check(err)
	if got := info.Mode().Perm(); got != os.FileMode(want) {
		ts.Fatalf("%s has mode %#o, want %#o", args[1], got, want)
	}
}

// cmdReplace edits a file in place, replacing every old with new, as a
// person editing an export would; it fails when old is absent:
//
//	replace <file> <old> <new>
func cmdReplace(ts *testscript.TestScript, neg bool, args []string) {
	usage(ts, neg, args, 3, "replace <file> <old> <new>")
	data := ts.ReadFile(args[0])
	if !strings.Contains(data, args[1]) {
		ts.Fatalf("%s does not contain %q", args[0], args[1])
	}
	file := ts.MkAbs(args[0])
	info, err := os.Stat(file)
	ts.Check(err)
	ts.Check(os.WriteFile(file, []byte(strings.ReplaceAll(data, args[1], args[2])), info.Mode().Perm()))
}

// cmdSiteSeed stores a document on the fake site:
//
//	site-seed <doctype> <name> <jsonfile>
func cmdSiteSeed(ts *testscript.TestScript, neg bool, args []string) {
	usage(ts, neg, args, 3, "site-seed <doctype> <name> <jsonfile>")
	var doc map[string]any
	ts.Check(json.Unmarshal([]byte(ts.ReadFile(args[2])), &doc))
	site(ts).seed(args[0], args[1], doc)
}

// cmdSiteSet changes one field of a document on the fake site, as an edit
// on the site would, and moves its modified time forward:
//
//	site-set <doctype> <name> <field> <value>
func cmdSiteSet(ts *testscript.TestScript, neg bool, args []string) {
	usage(ts, neg, args, 4, "site-set <doctype> <name> <field> <value>")
	ts.Check(site(ts).set(args[0], args[1], args[2], args[3]))
}

// cmdSiteGet writes one field of a document on the fake site to stdout:
//
//	site-get <doctype> <name> <field>
func cmdSiteGet(ts *testscript.TestScript, neg bool, args []string) {
	usage(ts, neg, args, 3, "site-get <doctype> <name> <field>")
	v, err := site(ts).get(args[0], args[1], args[2])
	ts.Check(err)
	if s, ok := v.(string); ok {
		_, _ = fmt.Fprintln(ts.Stdout(), s)
		return
	}
	data, err := json.Marshal(v)
	ts.Check(err)
	_, _ = fmt.Fprintln(ts.Stdout(), string(data))
}

// cmdSiteRequests writes the requests the fake site has served to stdout,
// one "<METHOD> <path>" per line:
//
//	site-requests
func cmdSiteRequests(ts *testscript.TestScript, neg bool, args []string) {
	usage(ts, neg, args, 0, "site-requests")
	// Taken before the loop: testscript replaces stdout only when a
	// command asks for the writer, so a site with no requests must still
	// leave stdout empty rather than the previous command's output.
	w := ts.Stdout()
	for _, r := range site(ts).requests() {
		_, _ = fmt.Fprintln(w, r)
	}
}

// cmdStdoutJSON fails unless the last command's stdout is exactly one JSON
// value, an object or an array of objects, each holding every given key:
//
//	stdout-json [key...]
func cmdStdoutJSON(ts *testscript.TestScript, neg bool, args []string) {
	if neg {
		ts.Fatalf("unsupported: ! stdout-json")
	}
	dec := json.NewDecoder(strings.NewReader(ts.ReadFile("stdout")))
	var value json.RawMessage
	if err := dec.Decode(&value); err != nil {
		ts.Fatalf("stdout is not JSON: %v", err)
	}
	if dec.More() {
		ts.Fatalf("stdout holds more than one JSON value")
	}
	objects := []json.RawMessage{value}
	if strings.HasPrefix(strings.TrimSpace(string(value)), "[") {
		if err := json.Unmarshal(value, &objects); err != nil {
			ts.Fatalf("stdout is not a JSON array: %v", err)
		}
	}
	for _, raw := range objects {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			ts.Fatalf("stdout is not a JSON object or an array of objects: %v", err)
		}
		for _, key := range args {
			if _, ok := obj[key]; !ok {
				ts.Fatalf("stdout JSON has no %q key", key)
			}
		}
	}
}

// cmdStderrError fails unless the last command's stderr is exactly one JSON
// object in the JSON error shape: the keys error, a non-empty string, code,
// equal to the argument, and retryable, a boolean, and no other key:
//
//	stderr-error <code>
func cmdStderrError(ts *testscript.TestScript, neg bool, args []string) {
	if neg {
		ts.Fatalf("unsupported: ! stderr-error")
	}
	if len(args) != 1 {
		ts.Fatalf("usage: stderr-error <code>")
	}
	dec := json.NewDecoder(strings.NewReader(ts.ReadFile("stderr")))
	var obj map[string]json.RawMessage
	if err := dec.Decode(&obj); err != nil {
		ts.Fatalf("stderr is not a JSON object: %v", err)
	}
	if dec.More() {
		ts.Fatalf("stderr holds more than one JSON value")
	}
	if len(obj) != 3 {
		ts.Fatalf("stderr JSON has %d keys, want error, code and retryable", len(obj))
	}
	var msg, code string
	var retryable bool
	for key, dst := range map[string]any{"error": &msg, "code": &code, "retryable": &retryable} {
		raw, ok := obj[key]
		if !ok {
			ts.Fatalf("stderr JSON has no %q key", key)
		}
		if err := json.Unmarshal(raw, dst); err != nil || string(raw) == "null" {
			ts.Fatalf("stderr JSON %q is %s, not a %T", key, raw, dst)
		}
	}
	if msg == "" {
		ts.Fatalf("stderr JSON error is empty")
	}
	if code != args[0] {
		ts.Fatalf("stderr JSON code is %q, want %q", code, args[0])
	}
}
