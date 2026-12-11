package services

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
)

func seedLogs(t *testing.T, dir string) string {
	t.Helper()
	logs := filepath.Join(dir, ".weg", "run", "logs")
	writeFiles(t, logs, map[string]string{
		"web.log":    "w1\nw2\nw3\n",
		"worker.log": "k1\n",
		"notes.txt":  "not a log\n",
	})
	return logs
}

func TestLogsOfOneService(t *testing.T) {
	seedLogs(t, newBench(t))
	f, out, errOut := testFactory()
	if err := execute(t, NewCmdLogs(f, nil), "web"); err != nil {
		t.Fatal(err)
	}
	if out.String() != "w1\nw2\nw3\n" || errOut.String() != "" {
		t.Errorf("stdout %q, stderr %q", out, errOut)
	}
}

func TestLogsLastLines(t *testing.T) {
	seedLogs(t, newBench(t))
	for args, want := range map[string]string{
		"web -n 2": "w2\nw3\n",
		"web -n 0": "",
		"-n 1":     "==> web <==\nw3\n\n==> worker <==\nk1\n",
	} {
		f, out, _ := testFactory()
		if err := execute(t, NewCmdLogs(f, nil), strings.Fields(args)...); err != nil {
			t.Fatal(err)
		}
		if out.String() != want {
			t.Errorf("logs %s printed %q, want %q", args, out, want)
		}
	}
}

func TestLogsErrors(t *testing.T) {
	dir := newBench(t)
	f, out, _ := testFactory()
	err := execute(t, NewCmdLogs(f, nil))
	wantExit(t, err, errs.ExitFailure)
	if !strings.Contains(err.Error(), "weg start") {
		t.Errorf("error %q does not point at weg start", err)
	}
	seedLogs(t, dir)
	wantExit(t, execute(t, NewCmdLogs(f, nil), "nosuch"), errs.ExitFailure)
	wantExit(t, execute(t, NewCmdLogs(f, nil), "../weg"), errs.ExitFailure)
	wantExit(t, execute(t, NewCmdLogs(f, nil), "web", "-n", "-1"), errs.ExitUsage)
	wantExit(t, execute(t, NewCmdLogs(f, nil), "web", "worker"), errs.ExitUsage)
	if out.String() != "" {
		t.Errorf("stdout = %q", out)
	}
}

func TestLogsFollow(t *testing.T) {
	logs := seedLogs(t, newBench(t))
	f, out, _ := testFactory()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- printLogs(ctx, &LogsOptions{IO: f.IOStreams, Lines: 1, Follow: true, Poll: 10 * time.Millisecond})
	}()
	waitFor(t, out, "==> worker <==\nk1\n")
	appendTo(t, filepath.Join(logs, "web.log"), "w4\n")
	waitFor(t, out, "k1\n\n==> web <==\nw4\n")
	appendTo(t, filepath.Join(logs, "web.log"), "w5\n")
	waitFor(t, out, "w4\nw5\n")
	writeFiles(t, logs, map[string]string{"socketio.log": "s1\n"})
	waitFor(t, out, "w5\n\n==> socketio <==\ns1\n")
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("follow ended with %v, want the cancellation", err)
	}
}

func TestLogsFollowAfterTruncationAndReplacement(t *testing.T) {
	logs := seedLogs(t, newBench(t))
	f, out, _ := testFactory()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		o := &LogsOptions{IO: f.IOStreams, Service: "worker", Lines: 5, Follow: true, Poll: 10 * time.Millisecond}
		_ = printLogs(ctx, o)
	}()
	waitFor(t, out, "k1\n")
	writeFiles(t, logs, map[string]string{"worker.log": "n\n"})
	waitFor(t, out, "k1\nn\n")
	// A new file of the same size replaces the log, as a rotation does.
	writeFiles(t, logs, map[string]string{"new.tmp": "r\n"})
	if err := os.Rename(filepath.Join(logs, "new.tmp"), filepath.Join(logs, "worker.log")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, out, "k1\nn\nr\n")
}

func waitFor(t *testing.T, out *syncBuffer, suffix string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.HasSuffix(out.String(), suffix) {
		if time.Now().After(deadline) {
			t.Fatalf("output %q does not end with %q", out, suffix)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func appendTo(t *testing.T, path, data string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString(data); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestLastLines(t *testing.T) {
	var big bytes.Buffer
	for i := range 20000 {
		big.WriteString(strings.Repeat("x", i%7) + "\n")
	}
	tests := []struct {
		name string
		data string
		n    int
		want string
	}{
		{"empty", "", 3, ""},
		{"fewer lines", "a\nb\n", 5, "a\nb\n"},
		{"exact", "a\nb\n", 2, "a\nb\n"},
		{"last one", "a\nb\n", 1, "b\n"},
		{"no final newline", "a\nb\nc", 2, "b\nc"},
		{"none", "a\n", 0, ""},
		{"blank lines count", "a\n\n\n", 2, "\n\n"},
		{"across chunks", big.String(), 15000, lastN(big.String(), 15000)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := lastLines(strings.NewReader(tt.data), int64(len(tt.data)), tt.n)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("lastLines(%d) = %d bytes, want %d", tt.n, len(got), len(tt.want))
			}
		})
	}
}

// lastN is lastLines done the slow way.
func lastN(s string, n int) string {
	lines := strings.SplitAfter(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines[len(lines)-n:], "")
}
