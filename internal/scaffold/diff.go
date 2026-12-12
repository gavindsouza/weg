package scaffold

import (
	"strconv"
	"strings"
)

// contextLines is how many unchanged lines a hunk keeps around a change.
const contextLines = 3

type diffOp struct {
	kind byte // ' ', '-' or '+'
	text string
}

// Diff returns a unified line diff from old to new, or "" when they are
// equal. It has hunks but no ---/+++ header; the caller names the files. The
// inputs are small, so it computes the longest common subsequence of lines
// in full.
func Diff(old, new []byte) string {
	a, b := splitLines(string(old)), splitLines(string(new))
	ops := editScript(a, b)
	var out strings.Builder
	for _, h := range hunks(ops) {
		out.WriteString(h)
	}
	return out.String()
}

// splitLines splits s into lines that keep their newline; a last line
// without one stays as it is, so "a" and "a\n" differ.
func splitLines(s string) []string {
	var lines []string
	for line := range strings.Lines(s) {
		lines = append(lines, line)
	}
	return lines
}

// editScript returns the lines of a and b in order, marked unchanged,
// removed or added.
func editScript(a, b []string) []diffOp {
	// lcs[i][j] is the length of the longest common subsequence of a[i:], b[j:].
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var ops []diffOp
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			ops = append(ops, diffOp{' ', a[i]})
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			ops = append(ops, diffOp{'-', a[i]})
			i++
		default:
			ops = append(ops, diffOp{'+', b[j]})
			j++
		}
	}
	for ; i < len(a); i++ {
		ops = append(ops, diffOp{'-', a[i]})
	}
	for ; j < len(b); j++ {
		ops = append(ops, diffOp{'+', b[j]})
	}
	return ops
}

// hunks groups ops into unified-diff hunks with contextLines of context,
// merging hunks whose context would touch.
func hunks(ops []diffOp) []string {
	var changed []int
	for i, op := range ops {
		if op.kind != ' ' {
			changed = append(changed, i)
		}
	}
	var out []string
	for n := 0; n < len(changed); {
		from := max(changed[n]-contextLines, 0)
		last := changed[n]
		n++
		for n < len(changed) && changed[n]-last <= 2*contextLines+1 {
			last = changed[n]
			n++
		}
		to := min(last+contextLines+1, len(ops))
		out = append(out, formatHunk(ops, from, to))
	}
	return out
}

func formatHunk(ops []diffOp, from, to int) string {
	oldStart, newStart := 1, 1
	for _, op := range ops[:from] {
		if op.kind != '+' {
			oldStart++
		}
		if op.kind != '-' {
			newStart++
		}
	}
	oldCount, newCount := 0, 0
	var body strings.Builder
	for _, op := range ops[from:to] {
		if op.kind != '+' {
			oldCount++
		}
		if op.kind != '-' {
			newCount++
		}
		body.WriteByte(op.kind)
		body.WriteString(op.text)
		if !strings.HasSuffix(op.text, "\n") {
			body.WriteString("\n\\ No newline at end of file\n")
		}
	}
	if oldCount == 0 {
		oldStart--
	}
	if newCount == 0 {
		newStart--
	}
	return "@@ -" + span(oldStart, oldCount) + " +" + span(newStart, newCount) + " @@\n" + body.String()
}

func span(start, count int) string {
	if count == 1 {
		return strconv.Itoa(start)
	}
	return strconv.Itoa(start) + "," + strconv.Itoa(count)
}
