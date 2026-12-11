// The documented-command check runs in make test, and so in make check:
// every weg command shown in README.md, CONTRIBUTING.md, docs/, the skills
// and the demo tapes must parse against the real command tree. A
// deliberately wrong example belongs in a ```text block, which is never
// checked.

package root

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// repoRoot is the repository root, from this package.
var repoRoot = filepath.Join("..", "..", "..")

// docLine is one weg command line found in a documentation file.
type docLine struct {
	file string // relative to the repository root
	line int
	text string
}

func TestDocumentedCommandsParse(t *testing.T) {
	t.Parallel()
	files := documentedFiles(t)
	if !slices.Contains(files, "README.md") {
		t.Fatal("README.md not found")
	}
	n := 0
	for _, f := range files {
		for _, l := range commandLines(t, f) {
			n++
			if err := checkCommand(t, l.text); err != nil {
				t.Errorf("%s:%d: %s: %v", l.file, l.line, l.text, err)
			}
		}
	}
	if n == 0 {
		t.Fatal("no weg commands found in the documentation")
	}
}

// documentedFiles lists, relative to the repository root, every file whose
// weg commands are checked. ADRs keep historical commands and the command
// reference is generated, so neither is read.
func documentedFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	for _, f := range []string{"README.md", "CONTRIBUTING.md"} {
		if _, err := os.Stat(filepath.Join(repoRoot, f)); err == nil {
			files = append(files, f)
		}
	}
	err := filepath.WalkDir(filepath.Join(repoRoot, "docs"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(repoRoot, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		switch {
		case d.IsDir() && rel == "docs/adr":
			return filepath.SkipDir
		case d.IsDir() || rel == "docs/reference/commands.md":
		case strings.HasSuffix(rel, ".md"),
			strings.HasPrefix(rel, "docs/demos/") && strings.HasSuffix(rel, ".tape"):
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	skills, err := filepath.Glob(filepath.Join(repoRoot, ".claude", "skills", "*", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range skills {
		rel, err := filepath.Rel(repoRoot, s)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, filepath.ToSlash(rel))
	}
	return files
}

// shellFences are the info strings of the fenced blocks that hold commands.
var shellFences = []string{"sh", "bash", "shell", "console"}

var (
	fenceRe   = regexp.MustCompile("^\\s*(`{3,}|~{3,})\\s*([^\\s`]*)")
	tapeRe    = regexp.MustCompile(`^\s*Type(?:@\S+)?\s+(.*)$`)
	envVarRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=("[^"]*"|'[^']*'|\S*)\s+`)
	promptsRe = regexp.MustCompile(`^\s*\$\s+`)
)

// commandLines returns the weg command lines of file: from a tape the
// text of each Type, from Markdown the lines of shell fences, with
// continuations joined, prompts and leading VAR=value words removed.
func commandLines(t *testing.T, file string) []docLine {
	t.Helper()
	raw := sourceLines(t, file)
	var out []docLine
	for i := 0; i < len(raw); i++ {
		start, text := raw[i].line, raw[i].text
		for strings.HasSuffix(text, `\`) && i+1 < len(raw) && raw[i+1].line == raw[i].line+1 {
			i++
			text = strings.TrimSuffix(text, `\`) + " " + strings.TrimSpace(raw[i].text)
		}
		text = promptsRe.ReplaceAllString(text, "")
		text = strings.TrimSpace(text)
		for envVarRe.MatchString(text) {
			text = envVarRe.ReplaceAllString(text, "")
		}
		if strings.HasPrefix(text, "weg ") {
			out = append(out, docLine{file: file, line: start, text: text})
		}
	}
	return out
}

// sourceLines returns the lines of file that may hold commands, numbered
// from 1: the text of each Type in a tape, and the lines inside shell
// fences in Markdown.
func sourceLines(t *testing.T, file string) []docLine {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot, file))
	if err != nil {
		t.Fatal(err)
	}
	tape := strings.HasSuffix(file, ".tape")
	var out []docLine
	var fence string // the open fence's marker, "" outside one
	var shell bool
	for i, l := range strings.Split(string(b), "\n") {
		n := i + 1
		if tape {
			if m := tapeRe.FindStringSubmatch(l); m != nil {
				out = append(out, docLine{file: file, line: n, text: tapeString(m[1])})
			}
			continue
		}
		m := fenceRe.FindStringSubmatch(l)
		switch {
		case fence == "" && m != nil:
			fence, shell = m[1], slices.Contains(shellFences, m[2])
		case fence != "" && m != nil && strings.HasPrefix(m[1], fence) && m[2] == "":
			fence = ""
		case fence != "" && shell:
			out = append(out, docLine{file: file, line: n, text: l})
		}
	}
	return out
}

// tapeString returns the text of a VHS string, which is quoted with double
// quotes, single quotes or backticks.
func tapeString(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, `"`) {
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
	}
	if len(s) >= 2 && (s[0] == '\'' || s[0] == '`') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// checkCommand parses line, which starts with "weg ", against a fresh
// tree: the subcommand must exist, its flags must parse and its arguments
// must pass its own check. Commands that take their arguments unparsed,
// such as bench, are checked only up to the command.
func checkCommand(t *testing.T, line string) error {
	t.Helper()
	words, err := shellWords(cutShell(line))
	if err != nil {
		return err
	}
	root, _ := newRoot(t)
	_, args, err := splitGlobals(root.PersistentFlags(), words[1:])
	if err != nil {
		return err
	}
	c, rest, err := root.Find(args)
	if err != nil {
		return err
	}
	if c.DisableFlagParsing {
		return nil
	}
	c.InitDefaultHelpFlag()
	c.InitDefaultVersionFlag()
	if err := c.ParseFlags(rest); err != nil {
		return err
	}
	pos := c.Flags().Args()
	// Every group runs, to print its help or refuse a word, so a word
	// left over at a group is an unknown subcommand.
	if c.HasSubCommands() && len(pos) > 0 {
		return errors.New("unknown command " + strconv.Quote(pos[0]) + " for " + strconv.Quote(c.CommandPath()))
	}
	return c.ValidateArgs(pos)
}

// cutShell returns line up to the first unquoted comment, pipe, list
// operator or redirection. A placeholder such as <site> is a word, not a
// redirection.
func cutShell(line string) string {
	free := unquotedBytes(line)
	for i := 0; i < len(line); i++ {
		if !free[i] {
			continue
		}
		if end, ok := placeholderEnd(line, i); ok {
			i = end
			continue
		}
		if shellOperator(line, i) {
			return line[:i]
		}
	}
	return line
}

// unquotedBytes reports, per byte of line, whether the shell would read it
// outside quotes and unescaped. Quotes and backslashes themselves are not.
func unquotedBytes(line string) []bool {
	free := make([]bool, len(line))
	var quote byte
	for i := 0; i < len(line); i++ {
		ch := line[i]
		switch {
		case ch == '\\' && quote != '\'':
			i++
		case quote == 0 && (ch == '\'' || ch == '"'):
			quote = ch
		case quote == 0:
			free[i] = true
		case ch == quote:
			quote = 0
		}
	}
	return free
}

// placeholderEnd returns the index of the > that closes a placeholder such
// as <site> starting at line[i].
func placeholderEnd(line string, i int) (int, bool) {
	if line[i] != '<' {
		return 0, false
	}
	end := strings.IndexAny(line[i:], "> \t")
	return i + end, end > 0 && line[i+end] == '>'
}

// shellOperator reports whether an unquoted line[i] starts a comment, a
// pipe, a list operator or a redirection.
func shellOperator(line string, i int) bool {
	wordStart := i == 0 || line[i-1] == ' ' || line[i-1] == '\t'
	switch line[i] {
	case '|', '&', ';', '<', '>':
		return true
	case '#':
		return wordStart
	case '2':
		return wordStart && strings.HasPrefix(line[i:], "2>")
	}
	return false
}

// shellWords splits line into words as a POSIX shell would quote them:
// single quotes keep everything, double quotes and backslashes escape.
func shellWords(line string) ([]string, error) {
	var words []string
	var cur strings.Builder
	inWord := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		switch {
		case ch == ' ' || ch == '\t':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
			}
			inWord = false
			continue
		case ch == '\'' || ch == '"':
			end, err := readQuoted(line, i, &cur)
			if err != nil {
				return nil, err
			}
			i = end
		case ch == '\\' && i+1 < len(line):
			i++
			cur.WriteByte(line[i])
		default:
			cur.WriteByte(ch)
		}
		inWord = true
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words, nil
}

// readQuoted writes the text of the quoted string that starts at line[i]
// to cur and returns the index of its closing quote.
func readQuoted(line string, i int, cur *strings.Builder) (int, error) {
	q := line[i]
	for i++; i < len(line); i++ {
		ch := line[i]
		switch {
		case ch == q:
			return i, nil
		case q == '"' && ch == '\\' && i+1 < len(line) && strings.IndexByte("\"\\$`", line[i+1]) >= 0:
			i++
			cur.WriteByte(line[i])
		default:
			cur.WriteByte(ch)
		}
	}
	return 0, errors.New("unterminated quote")
}

// TestShellHelpers pins the line handling the documented-command check
// relies on.
func TestShellHelpers(t *testing.T) {
	t.Parallel()
	cuts := map[string]string{
		`weg site list --json | jq .`:         `weg site list --json `,
		`weg doc get User <name> # one user`:  `weg doc get User <name> `,
		`weg db query 'a > b' > out.txt`:      `weg db query 'a > b' `,
		`weg sync && weg start`:               `weg sync `,
		`weg sync 2>/dev/null`:                `weg sync `,
		`weg doc get "a#b" x#y`:               `weg doc get "a#b" x#y`,
		`weg remote clone <url> <dir>; ls`:    `weg remote clone <url> <dir>`,
		`weg db query "select 1" < in.sql`:    `weg db query "select 1" `,
		`weg call frappe.ping --site=<site>`:  `weg call frappe.ping --site=<site>`,
		`weg exec -- sh -c 'echo "$x" | cat'`: `weg exec -- sh -c 'echo "$x" | cat'`,
	}
	for in, want := range cuts {
		if got := cutShell(in); got != want {
			t.Errorf("cutShell(%q) = %q, want %q", in, got, want)
		}
	}
	words, err := shellWords(`weg db query "select \"a\" from t" 'it''s' a\ b <site>`)
	want := []string{"weg", "db", "query", `select "a" from t`, "its", "a b", "<site>"}
	if err != nil || !slices.Equal(words, want) {
		t.Errorf("shellWords = %q, %v; want %q", words, err, want)
	}
	if _, err := shellWords(`weg doc get "User`); err == nil {
		t.Error("an unterminated quote parsed")
	}
}
