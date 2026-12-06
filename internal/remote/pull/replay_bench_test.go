/*
Copyright © 2025 Gavin <me@gavv.in>

Benchmark of the two replay writers on one long history.
*/
package pull

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/run"
)

const (
	benchCommits = 2000
	benchFiles   = 200
)

// benchBody is the bytes of file i as written by commit rev: about 1 KB.
func benchBody(i, rev int) []byte {
	return fmt.Appendf(nil, "{\n \"name\": \"s%03d\",\n \"revision\": %d,\n \"script\": %q\n}\n",
		i, rev, fmt.Sprintf("%0900d", rev))
}

// benchStart returns a repository whose only commit holds benchFiles export
// files, and the benchCommits commits to replay on top of it.
func benchStart(b *testing.B) (string, []gitx.ReplayCommit) {
	b.Helper()
	b.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	b.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	b.Setenv("GIT_AUTHOR_NAME", "Bench")
	b.Setenv("GIT_AUTHOR_EMAIL", "bench@example.com")
	b.Setenv("GIT_COMMITTER_NAME", "Bench")
	b.Setenv("GIT_COMMITTER_EMAIL", "bench@example.com")
	b.Setenv("GIT_AUTHOR_DATE", fixedGitDate)
	b.Setenv("GIT_COMMITTER_DATE", fixedGitDate)

	dir := b.TempDir()
	path := func(i int) string { return fmt.Sprintf("module/server_script/s%03d.json", i) }
	if err := os.MkdirAll(dir+"/module/server_script", 0o755); err != nil {
		b.Fatal(err)
	}
	for i := range benchFiles {
		if err := os.WriteFile(dir+"/"+path(i), benchBody(i, 0), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"commit", "-q", "-m", "start"}} {
		if err := (run.Exec{}).Run(b.Context(), run.Cmd{Name: "git", Args: args, Dir: dir}); err != nil {
			b.Fatal(err)
		}
	}

	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		b.Fatal(err)
	}
	when := time.Date(2026, 1, 1, 8, 0, 0, 0, berlin)
	var commits []gitx.ReplayCommit
	next := benchFiles // the next new file
	for n := range benchCommits {
		c := gitx.ReplayCommit{
			Author:  "Bench Author <author@example.com>",
			Date:    when.Add(time.Duration(n) * time.Hour).Format(time.RFC3339),
			Message: fmt.Sprintf("change %d\n", n),
			Label:   fmt.Sprintf("v%d", n),
		}
		i := n % benchFiles
		c.Writes = []gitx.FileWrite{{Path: path(i), Mode: gitx.ModeFile, Data: benchBody(i, n+1)}}
		if n%10 == 9 {
			c.Removed = []string{path(n / 10)}
			c.Writes = append(c.Writes, gitx.FileWrite{Path: path(next), Mode: gitx.ModeFile, Data: benchBody(next, n+1)})
			next++
		}
		commits = append(commits, c)
	}
	return dir, commits
}

// BenchmarkReplayWriters replays the same 2,000 commits onto a copy of the
// same repository with each writer.
func BenchmarkReplayWriters(b *testing.B) {
	start, commits := benchStart(b)
	for _, w := range []struct {
		name string
		kind writerKind
	}{{"per-commit", writerPerCommit}, {"fast-import", writerFastImport}} {
		b.Run(w.name, func(b *testing.B) {
			e := &engine{git: gitx.New(run.Exec{}), writer: w.kind}
			for range b.N {
				b.StopTimer()
				dir := copyTree(b, start)
				head := gitRun(b, dir, "rev-parse", "HEAD")
				b.StartTimer()
				wr := e.newReplayWriter(dir, head, map[string]bool{})
				for _, c := range commits {
					if _, err := wr.Commit(b.Context(), c); err != nil {
						b.Fatal(err)
					}
				}
				if _, err := wr.Finish(b.Context()); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(benchCommits*b.N)/b.Elapsed().Seconds(), "commits/s")
		})
	}
}
