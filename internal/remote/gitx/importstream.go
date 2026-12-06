/*
Copyright © 2025 Gavin <me@gavv.in>

The git fast-import stream a history replay is written as: quoted paths,
idents and raw dates as git commit would record them, messages after git's
cleanup, and the reset and commit commands themselves.
*/

package gitx

import (
	"bufio"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
)

// quotePath C-quotes p for a fast-import M or D line. Every path is quoted,
// so a leading dash, a space or a glob character needs no special case.
// Control bytes are written as octal escapes; other bytes, non-ASCII
// included, pass through as fast-import reads them. An empty path, a
// newline or a NUL is refused: no export file is named that way.
func quotePath(p string) (string, error) {
	if p == "" || strings.ContainsAny(p, "\n\x00") {
		return "", errs.Failure(errs.CodeUnsafeArgument,
			fmt.Sprintf("refusing path %q in a fast-import stream", p), nil)
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := range len(p) {
		switch c := p[i]; {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&b, "\\%03o", c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String(), nil
}

// rawDate turns the RFC 3339 date the per-commit writer passed to --date
// into fast-import's raw format, "<unix seconds> <+hhmm>". It reads the text
// rather than a time.Time because git reads the text: an offset with
// seconds is already cut to minutes there. git refuses dates before 1970,
// and so does rawDate.
func rawDate(date string) (string, error) {
	t, err := time.Parse(time.RFC3339, date)
	if err != nil {
		return "", errs.Failure(errs.CodeFailure, fmt.Sprintf("invalid commit date %q", date), err)
	}
	if t.Unix() < 0 {
		return "", errs.Failure(errs.CodeFailure,
			fmt.Sprintf("invalid commit date %q: git refuses dates before 1970", date), nil)
	}
	return fmt.Sprintf("%d %s", t.Unix(), t.Format("-0700")), nil
}

// signOff is the trailer git commit's empty-message check passes over.
const signOff = "Signed-off-by: "

// cleanMessage applies the cleanup git commit -m applies under
// commit.cleanup mode, with comment as core.commentChar for "strip". Like
// -m it first completes the last line. An empty result is an error, as git
// commit aborts on an empty message.
func cleanMessage(msg, mode, comment string) (string, error) {
	if msg != "" && !strings.HasSuffix(msg, "\n") {
		msg += "\n"
	}
	switch mode {
	case "verbatim":
		if msg == "" {
			return "", errs.Failure(errs.CodeFailure, "empty commit message", nil)
		}
		return msg, nil
	case "", "default", "whitespace", "scissors":
		msg = stripSpace(msg, "")
	case "strip":
		msg = stripSpace(msg, comment)
	default:
		return "", errs.Failure(errs.CodeConfig, fmt.Sprintf("invalid commit.cleanup mode %q", mode), nil)
	}
	for line := range strings.Lines(msg) {
		if !strings.HasPrefix(line, signOff) && strings.TrimRight(line, " \t\r\n") != "" {
			return msg, nil
		}
	}
	return "", errs.Failure(errs.CodeFailure, "empty commit message", nil)
}

// stripSpace ports git's strbuf_stripspace: trailing whitespace goes from
// every line, lines starting with comment go when comment is set, runs of
// blank lines become one, and blank lines at either end go.
func stripSpace(msg, comment string) string {
	var b strings.Builder
	blank := false
	for line := range strings.Lines(msg) {
		if comment != "" && strings.HasPrefix(line, comment) {
			continue
		}
		line = strings.TrimRight(line, " \t\r\n")
		if line == "" {
			blank = true
			continue
		}
		if blank && b.Len() > 0 {
			b.WriteByte('\n')
		}
		blank = false
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}

// splitIdent splits "Name <email>" as git's split_ident_line does for
// --author: the name is the text before the first '<' without trailing
// whitespace, the email what lies between it and the next '>'.
func splitIdent(s string) (name, email string, ok bool) {
	lt := strings.IndexByte(s, '<')
	if lt < 0 {
		return "", "", false
	}
	gt := strings.IndexByte(s[lt+1:], '>')
	if gt < 0 {
		return "", "", false
	}
	return strings.TrimRight(s[:lt], " \t\r\n"), s[lt+1 : lt+1+gt], true
}

// formatIdent builds the ident line git commit records for name and email
// at a raw date, removing what git's fmt_ident removes: crud at both ends
// and '<', '>' and newlines anywhere. A name with nothing else left is
// refused, as git refuses it.
func formatIdent(name, email, date string) (string, error) {
	name = withoutCrud(name)
	if name == "" {
		return "", errs.Failure(errs.CodeFailure, fmt.Sprintf("empty ident name (for <%s>)", email), nil)
	}
	return name + " <" + withoutCrud(email) + "> " + date, nil
}

// withoutCrud is git's strbuf_addstr_without_crud, byte by byte so bytes
// that are not UTF-8 pass through unchanged.
func withoutCrud(s string) string {
	for s != "" && isCrud(s[0]) {
		s = s[1:]
	}
	for s != "" && isCrud(s[len(s)-1]) {
		s = s[:len(s)-1]
	}
	var b strings.Builder
	for i := range len(s) {
		if c := s[i]; c != '\n' && c != '<' && c != '>' {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// isCrud is git's ident.c crud().
func isCrud(c byte) bool {
	return c <= ' ' || strings.IndexByte(",:;<>\"\\'", c) >= 0
}

// isUTF8Encoding reports whether an i18n.commitEncoding value means UTF-8,
// as git's is_encoding_utf8 does; unset means UTF-8.
func isUTF8Encoding(name string) bool {
	return name == "" || strings.EqualFold(name, "utf-8") || strings.EqualFold(name, "utf8")
}

// The stream writers below leave write errors to bufio.Writer, which keeps
// the first one and returns it from Flush.

// writeReset points ref at start ("" leaves it unborn), so the next commit
// on ref has start as its parent.
func writeReset(w *bufio.Writer, ref, start string) {
	_, _ = w.WriteString("reset " + ref + "\n")
	if start != "" {
		_, _ = w.WriteString("from " + start + "\n")
	}
	_ = w.WriteByte('\n')
}

// importFile is one file a commit in the stream writes: its quoted path,
// its git mode and its bytes.
type importFile struct {
	path string
	mode uint32
	data []byte
}

// writeCommit adds one commit on ref. author and committer are ident lines
// with their raw dates, msg is already cleaned, and removed holds quoted
// paths. Removals come first, so a path removed and written in one commit
// ends up written. An encoding header is written only for an encoding other
// than UTF-8.
func writeCommit(w *bufio.Writer, ref, author, committer, encoding, msg string, removed []string, files []importFile) {
	_, _ = w.WriteString("commit " + ref + "\nauthor " + author + "\ncommitter " + committer + "\n")
	if !isUTF8Encoding(encoding) {
		_, _ = w.WriteString("encoding " + encoding + "\n")
	}
	_, _ = w.WriteString("data " + strconv.Itoa(len(msg)) + "\n" + msg)
	for _, p := range removed {
		_, _ = w.WriteString("D " + p + "\n")
	}
	for _, f := range files {
		_, _ = w.WriteString("M " + strconv.FormatUint(uint64(f.mode), 8) + " inline " + f.path +
			"\ndata " + strconv.Itoa(len(f.data)) + "\n")
		_, _ = w.Write(f.data)
		_ = w.WriteByte('\n')
	}
	_ = w.WriteByte('\n')
}
