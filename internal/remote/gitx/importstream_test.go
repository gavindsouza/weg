package gitx

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // Europe/Berlin without the host's zoneinfo

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

const testCommitter = "Replay Committer <committer@example.com>"

// realGit runs git in dir with no user or system config and a fixed
// committer, plus env, and returns its standard output.
func realGit(t *testing.T, dir, stdin string, env []string, args ...string) (string, error) {
	t.Helper()
	full := append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_COMMITTER_NAME=Replay Committer", "GIT_COMMITTER_EMAIL=committer@example.com",
		"GIT_AUTHOR_NAME=Replay Author", "GIT_AUTHOR_EMAIL=author@example.com",
		"GIT_CEILING_DIRECTORIES="+dir)
	out, err := run.Exec{}.Output(t.Context(), run.Cmd{
		Name: "git", Args: args, Dir: dir,
		Env: append(full, env...), Stdin: strings.NewReader(stdin),
	})
	return string(out), err
}

// gitRepo returns a fresh repository for commits made by realGit.
func gitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if _, err := realGit(t, dir, "", nil, "init", "-q", "."); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestQuotePath(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ in, want string }{
		{"a b/c d.json", `"a b/c d.json"`},
		{`say "q".json`, `"say \"q\".json"`},
		{`back\slash.json`, `"back\\slash.json"`},
		{"tab\there.json", `"tab\011here.json"`},
		{"del\x7f.json", `"del\177.json"`},
		{"ü/naïve.json", "\"ü/naïve.json\""},
		{"-rf.json", `"-rf.json"`},
		{"sales_[old].json", `"sales_[old].json"`},
		{"*.json", `"*.json"`},
	} {
		got, err := quotePath(tt.in)
		if err != nil || got != tt.want {
			t.Errorf("quotePath(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
		}
	}
	for _, bad := range []string{"", "new\nline.json", "nul\x00.json"} {
		_, err := quotePath(bad)
		if e, ok := errors.AsType[*errs.Error](err); !ok || e.Code != errs.CodeUnsafeArgument {
			t.Errorf("quotePath(%q) err = %v, want %s", bad, err, errs.CodeUnsafeArgument)
		}
	}
}

// berlin formats a Europe/Berlin wall-clock time as the per-commit writer
// formats a replayed commit's date.
func berlin(t *testing.T, month time.Month, day, hour int, offset string) string {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	s := time.Date(2026, month, day, hour, 30, 0, 0, loc).Format(time.RFC3339)
	if !strings.HasSuffix(s, offset) {
		t.Fatalf("%s is not on the %s side of the switch", s, offset)
	}
	return s
}

func TestRawDateMatchesGit(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ in, want string }{
		{"2026-06-01T12:00:00Z", "1780315200 +0000"},
		{"2026-06-01T12:00:00-00:00", "1780315200 +0000"},
		{"2026-06-01T12:00:00+05:30", "1780295400 +0530"},
		{"2026-06-01T12:00:00+05:45", "1780294500 +0545"},
		{"2026-01-15T08:00:00-03:30", "1768476600 -0330"},
		{"2026-06-01T12:00:00+12:45", "1780269300 +1245"},
		{"2026-06-01T12:00:00+14:00", "1780264800 +1400"},
		{"1970-01-01T00:00:00Z", "0 +0000"},
		{berlin(t, time.March, 29, 1, "+01:00"), "1774744200 +0100"},
		{berlin(t, time.March, 29, 3, "+02:00"), "1774747800 +0200"},
		{berlin(t, time.October, 25, 1, "+02:00"), "1792884600 +0200"},
		{berlin(t, time.October, 25, 3, "+01:00"), "1792895400 +0100"},
	} {
		got, err := rawDate(tt.in)
		if err != nil || got != tt.want {
			t.Errorf("rawDate(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
		}
		ident, err := realGit(t, t.TempDir(), "", []string{"GIT_COMMITTER_DATE=" + tt.in}, "var", "GIT_COMMITTER_IDENT")
		if err != nil {
			t.Fatalf("git var for %s: %v", tt.in, err)
		}
		if gitDate := strings.TrimPrefix(strings.TrimSpace(ident), testCommitter+" "); gitDate != got {
			t.Errorf("%s: git records %q, rawDate gives %q", tt.in, gitDate, got)
		}
	}
	for _, bad := range []string{"1969-12-31T23:59:59Z", "", "2026-06-01 12:00:00"} {
		if got, err := rawDate(bad); err == nil {
			t.Errorf("rawDate(%q) = %q, want an error", bad, got)
		}
	}
	if _, err := realGit(t, t.TempDir(), "", []string{"GIT_COMMITTER_DATE=1969-12-31T23:59:59Z"},
		"var", "GIT_COMMITTER_IDENT"); err == nil {
		t.Error("git accepted a date before 1970; rawDate refuses it")
	}
}

// cleanupMessages are messages a site's Version may carry.
var cleanupMessages = []string{
	"Update ToDo  \n",
	"no newline",
	"\n\nsubject\n\n\n\nbody\n\n\n",
	"   \n\t\n",
	"",
	"subject\r\n\r\nbody\r\n",
	"subject\n\n\tindented body\n\t  more\n",
	"# heading\nsubject\n",
	"subject\n#comment\n\n\nbody",
	"; semicolon\nsubject\n;also\n",
	"trailing tab\t\nx \t \n",
	"vertical\v\nform\f\n",
	"  indented subject\n",
	"ünïcode   \n\n\n",
}

func TestCleanMessageMatchesStripspace(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, msg := range cleanupMessages {
		for _, tt := range []struct {
			mode, comment string
			args          []string
		}{
			{"whitespace", "", []string{"stripspace"}},
			{"default", "", []string{"stripspace"}},
			{"strip", "#", []string{"-c", "core.commentChar=#", "stripspace", "--strip-comments"}},
			{"strip", ";", []string{"-c", "core.commentChar=;", "stripspace", "--strip-comments"}},
		} {
			want, err := realGit(t, dir, msg, nil, tt.args...)
			if err != nil {
				t.Fatal(err)
			}
			got, err := cleanMessage(msg, tt.mode, tt.comment)
			if want == "" {
				if err == nil {
					t.Errorf("cleanMessage(%q, %s %q) = %q, want an error for an empty message",
						msg, tt.mode, tt.comment, got)
				}
				continue
			}
			if err != nil || got != want {
				t.Errorf("cleanMessage(%q, %s %q) = %q, %v; git stripspace gives %q",
					msg, tt.mode, tt.comment, got, err, want)
			}
		}
	}
}

// TestCleanMessageMatchesGitCommit checks the message and the empty-message
// rule against the commits git commit -m makes under each cleanup mode.
func TestCleanMessageMatchesGitCommit(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t)
	msgs := append([]string{"Signed-off-by: a <a@x>\n", "Signed-off-by: a <a@x>\n\nbody", "x"}, cleanupMessages...)
	for _, msg := range msgs {
		for _, mode := range []string{"verbatim", "whitespace", "strip", "scissors"} {
			got, err := cleanMessage(msg, mode, "#")
			_, gitErr := realGit(t, dir, "", nil, "commit", "-q", "--allow-empty", "--cleanup="+mode, "--message="+msg)
			if (err == nil) != (gitErr == nil) {
				t.Errorf("cleanMessage(%q, %s) err = %v; git commit err = %v", msg, mode, err, gitErr)
				continue
			}
			if gitErr != nil {
				continue
			}
			obj, err := realGit(t, dir, "", nil, "cat-file", "commit", "HEAD")
			if err != nil {
				t.Fatal(err)
			}
			if _, want, _ := strings.Cut(obj, "\n\n"); got != want {
				t.Errorf("cleanMessage(%q, %s) = %q; git commit records %q", msg, mode, got, want)
			}
		}
	}
	if _, err := cleanMessage("x", "bogus", "#"); err == nil {
		t.Error("cleanMessage accepted an unknown cleanup mode")
	}
}

func TestSplitIdent(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		in, name, email string
		ok              bool
	}{
		{"Jane Doe <jane@example.com>", "Jane Doe", "jane@example.com", true},
		{"Jane \t <jane@x>", "Jane", "jane@x", true},
		{"<jane@x>", "", "jane@x", true},
		{"Jane <a> <b>", "Jane", "a", true},
		{"Jane <jane@x", "", "", false},
		{"Jane", "", "", false},
	} {
		name, email, ok := splitIdent(tt.in)
		if name != tt.name || email != tt.email || ok != tt.ok {
			t.Errorf("splitIdent(%q) = %q, %q, %v; want %q, %q, %v",
				tt.in, name, email, ok, tt.name, tt.email, tt.ok)
		}
	}
}

// TestSplitIdentAuthorMatchesGitCommit checks splitIdent and formatIdent
// together against the author line git commit --author records.
func TestSplitIdentAuthorMatchesGitCommit(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t)
	const date = "2026-06-01T12:00:00+05:45"
	raw, err := rawDate(date)
	if err != nil {
		t.Fatal(err)
	}
	for _, author := range []string{
		"Jane Doe <jane@example.com>",
		`"Bob., <b@x>`,
		" , Bob Jr. ; <  b@x ;> ",
		"Zoë Ünal <zoe@example.com>",
		"Jane <>",
		",, <b@x>",
		"<b@x>",
	} {
		name, email, ok := splitIdent(author)
		if !ok {
			t.Fatalf("splitIdent(%q) failed", author)
		}
		got, err := formatIdent(name, email, raw)
		_, gitErr := realGit(t, dir, "", nil, "commit", "-q", "--allow-empty",
			"--author="+author, "--date="+date, "--message=m")
		if (err == nil) != (gitErr == nil) {
			t.Errorf("formatIdent for %q err = %v; git commit err = %v", author, err, gitErr)
			continue
		}
		if gitErr != nil {
			continue
		}
		obj, err := realGit(t, dir, "", nil, "cat-file", "commit", "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		if want := "\nauthor " + got + "\n"; !strings.Contains(obj, want) {
			t.Errorf("author %q: formatIdent gives %q; git commit records\n%s", author, got, obj)
		}
	}
}

func TestStreamEncodingIsUTF8(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]bool{
		"": true, "UTF-8": true, "utf-8": true, "utf8": true, "Utf8": true,
		"ISO-8859-1": false, "latin1": false, "utf-16": false,
	} {
		if got := isUTF8Encoding(in); got != want {
			t.Errorf("isUTF8Encoding(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestStreamTwoCommits(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	w := bufio.NewWriter(&buf)
	const ref = "refs/weg/replay"
	writeReset(w, ref, "0123456789abcdef0123456789abcdef01234567")
	writeCommit(w, ref, "Jane <jane@x> 1780294500 +0545", "Replay <r@x> 1780294500 +0545", "", "Add a\n",
		nil, []importFile{{`"custom/a b.json"`, ModeFile, []byte("{}\n")}})
	writeCommit(w, ref, "Bob <bob@x> 1780295400 +0530", "Replay <r@x> 1780295400 +0530", "UTF-8", "Move\n",
		[]string{`"custom/a b.json"`}, []importFile{{`"custom/c.json"`, ModeFile, []byte(`{"x":1}`)}})
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	want := "reset refs/weg/replay\n" +
		"from 0123456789abcdef0123456789abcdef01234567\n" +
		"\n" +
		"commit refs/weg/replay\n" +
		"author Jane <jane@x> 1780294500 +0545\n" +
		"committer Replay <r@x> 1780294500 +0545\n" +
		"data 6\n" +
		"Add a\n" +
		"M 100644 inline \"custom/a b.json\"\n" +
		"data 3\n" +
		"{}\n" +
		"\n" +
		"\n" +
		"commit refs/weg/replay\n" +
		"author Bob <bob@x> 1780295400 +0530\n" +
		"committer Replay <r@x> 1780295400 +0530\n" +
		"data 5\n" +
		"Move\n" +
		"D \"custom/a b.json\"\n" +
		"M 100644 inline \"custom/c.json\"\n" +
		"data 7\n" +
		"{\"x\":1}\n" +
		"\n"
	if got := buf.String(); got != want {
		t.Errorf("stream =\n%q\nwant\n%q", got, want)
	}
}

func TestStreamUnbornResetAndEncoding(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	w := bufio.NewWriter(&buf)
	writeReset(w, "refs/weg/replay", "")
	writeCommit(w, "refs/weg/replay", "A <a@x> 0 +0000", "C <c@x> 0 +0000", "ISO-8859-1", "m\n", nil, nil)
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	want := "reset refs/weg/replay\n\n" +
		"commit refs/weg/replay\nauthor A <a@x> 0 +0000\ncommitter C <c@x> 0 +0000\n" +
		"encoding ISO-8859-1\ndata 2\nm\n\n"
	if got := buf.String(); got != want {
		t.Errorf("stream = %q, want %q", got, want)
	}
}
