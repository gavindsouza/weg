package wegtoml

import (
	"bytes"
	"errors"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2/unstable"

	"github.com/gavindsouza/weg/internal/errs"
)

// Quote renders s as a TOML string value, escaped as the encoder does, so a
// template can write a value without building TOML by hand.
func Quote(s string) (string, error) {
	return quoteValue(s)
}

// ReplaceToolWeg returns the pyproject.toml src with its [tool.weg] block
// replaced by block, which holds only [tool.weg...] tables. Every top-level
// table or array-table header whose path starts with tool.weg goes, with its
// keys and the comment lines directly above it. The block takes the place
// where the first of them stood, or is appended after one blank line when
// there was none. Everything else, comments and other tools' tables
// included, stays byte for byte.
//
// It refuses a dotted key such as weg.frappe.version written inside [tool],
// which no header removal can reach. The result must decode, and its weg
// Config must equal the block's own, or nothing is returned.
func ReplaceToolWeg(src, block []byte) ([]byte, error) {
	entries, err := scan(src)
	if err != nil {
		return nil, errs.Usage(errs.CodeConfig, "pyproject.toml: "+err.Error())
	}
	root := []string{"tool", "weg"}
	for _, e := range entries {
		if e.kind == unstable.KeyValue && len(e.path) >= 2 && hasPrefix(e.path, root) && len(e.table) < len(root) {
			return nil, errs.Usage(errs.CodeConfig,
				"pyproject.toml: [tool.weg] is written with dotted keys ("+strings.Join(e.path, ".")+"); edit it by hand")
		}
	}
	d := &Doc{file: pyprojectFile, src: src, entries: entries}
	var spans [][2]int
	for i, e := range entries {
		if isHeader(e) && hasPrefix(e.path, root) {
			spans = append(spans, [2]int{d.leadStart(i), ownEnd(entries, i)})
		}
	}
	out := slices.Clone(src)
	pos := len(out)
	if len(spans) > 0 {
		pos = spans[0][0]
	}
	for _, s := range slices.Backward(spans) {
		out = removeSpan(out, s[0], s[1])
	}
	pos = min(pos, len(out))
	if len(block) > 0 && block[len(block)-1] != '\n' {
		block = append(slices.Clone(block), '\n')
	}
	out = insertBlock(out, pos, string(block))
	if err := sameWegConfig(out, block); err != nil {
		return nil, err
	}
	return out, nil
}

// ownEnd returns the end of header i's own lines: its keys and the comments
// among them, less the comment lines that lead the next header.
func ownEnd(entries []entry, i int) int {
	next := len(entries)
	for j := i + 1; j < len(entries); j++ {
		if isHeader(entries[j]) {
			next = j
			break
		}
	}
	last := next - 1
	if next < len(entries) {
		for last > i && entries[last].kind == unstable.Comment && entries[last].end == entries[last+1].start {
			last--
		}
	}
	return entries[last].end
}

// sameWegConfig checks that out decodes and that its weg config is exactly
// the one block decodes to.
func sameWegConfig(out, block []byte) error {
	got, err := Decode(pyprojectFile, out)
	if err != nil {
		return err
	}
	want, err := Decode(pyprojectFile, block)
	if err != nil {
		return err
	}
	got.project, want.project = "", ""
	a, aerr := Encode(normalize(got))
	b, berr := Encode(normalize(want))
	if err := errors.Join(aerr, berr); err != nil {
		return err
	}
	if !bytes.Equal(a, b) {
		return errs.Failure(errs.CodeConfig,
			"pyproject.toml: the [tool.weg] block would not read back as written; nothing changed",
			errors.New("decoded config differs from the block's"))
	}
	return nil
}
