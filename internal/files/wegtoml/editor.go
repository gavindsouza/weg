package wegtoml

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/pelletier/go-toml/v2/unstable"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/fsutil"
)

// Doc is a weg.toml or pyproject.toml open for editing. Each edit splices
// only the bytes it changes, so comments, blank lines and key order outside
// the edited block survive. After a splice the new bytes are decoded and
// validated, and the edit is kept only when the decoded config equals the
// old one plus exactly that change; otherwise the Doc stays as it was.
type Doc struct {
	path    string
	file    string
	prefix  []string
	src     []byte
	entries []entry
	cfg     Config
}

// entry is one top-level TOML expression: a comment line, a table or
// array-table header, or a key/value. start and end cover whole lines,
// trailing comment and newline included.
type entry struct {
	kind  unstable.Kind
	path  []string // full key path; for a key/value, its table's path plus its key
	table []string // for a key/value, the path of the header it sits under
	start int
	end   int
	value [2]int // byte span of a key/value's value
}

// Open reads the file at path for editing.
func Open(path string) (*Doc, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, errs.Failure(errs.CodeConfig, "read "+filepath.Base(path), err)
	}
	return Parse(path, src)
}

// Parse prepares src for editing. name is the file's path; its base name
// selects the layout, and Save writes back to it.
func Parse(name string, src []byte) (*Doc, error) {
	d := &Doc{path: name, file: filepath.Base(name)}
	if d.file == pyprojectFile {
		d.prefix = []string{"tool", "weg"}
	}
	if err := d.load(src); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *Doc) load(src []byte) error {
	cfg, err := Decode(d.file, src)
	if err != nil {
		return err
	}
	entries, err := scan(src)
	if err != nil {
		return errs.Usage(errs.CodeConfig, fmt.Sprintf("%s: %v", d.file, err))
	}
	d.src, d.entries, d.cfg = src, entries, cfg
	return nil
}

// Config returns the document's config, validated.
func (d *Doc) Config() (Config, error) {
	if err := Validate(d.cfg); err != nil {
		return Config{}, err
	}
	return d.cfg, nil
}

// Bytes returns the document as it now stands.
func (d *Doc) Bytes() []byte {
	return slices.Clone(d.src)
}

// Save writes the document back to its file atomically, keeping the file's
// mode, or 0644 for a file that does not exist yet.
func (d *Doc) Save() error {
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(d.path); err == nil {
		mode = info.Mode().Perm()
	}
	if err := fsutil.AtomicWrite(d.path, d.src, mode); err != nil {
		return errs.Failure(errs.CodeConfig, "write "+d.file, err)
	}
	return nil
}

// AddApp adds [apps.<name>] after the last app's block.
func (d *Doc) AddApp(name string, app AppSettings) error {
	if _, ok := d.cfg.Apps[name]; ok {
		return d.usage("app %q is already in [apps]", name)
	}
	if d.inline(d.at("apps", name)) {
		return d.inlineErr(name)
	}
	block, err := d.render(map[string]any{"apps": map[string]AppSettings{name: app}}, 1)
	if err != nil {
		return err
	}
	pos := d.regionEnd()
	if i := d.lastHeader(func(e entry) bool { return hasPrefix(e.path, d.at("apps")) }); i >= 0 {
		pos = d.blockEnd(i)
	}
	want := d.cloneConfig()
	want.Apps[name] = app
	return d.apply(insertBlock(d.src, pos, block), want)
}

// RemoveApp removes the [apps.<name>] block. frappe and any app a site
// installs stay.
func (d *Doc) RemoveApp(name string) error {
	if _, ok := d.cfg.Apps[name]; !ok {
		return d.usage("app %q is not in [apps]", name)
	}
	if name == frappeApp {
		return d.usage("frappe cannot be removed from [apps]")
	}
	for _, site := range d.cfg.Sites {
		if slices.Contains(site.Apps, name) {
			return d.usage("app %q is installed on site %q; remove it from the site first", name, site.Name)
		}
	}
	i := d.findHeader(unstable.Table, d.at("apps", name), 0)
	if i < 0 || d.inline(d.at("apps", name)) {
		return d.inlineErr(name)
	}
	want := d.cloneConfig()
	delete(want.Apps, name)
	return d.apply(removeSpan(d.src, d.leadStart(i), d.blockEnd(i)), want)
}

// SetFrappeVersion sets [frappe] version, validated against the supported
// versions. It replaces only the value, adds the key as the last key of
// [frappe], or adds [frappe] when it is missing.
func (d *Doc) SetFrappeVersion(v string) error {
	if _, err := compat.Resolve(v); err != nil {
		return d.usage("frappe.version: %v", err)
	}
	quoted, err := quoteValue(v)
	if err != nil {
		return err
	}
	want := d.cloneConfig()
	want.Frappe.Version = v
	key := d.at("frappe", "version")
	if i := d.findEntry(unstable.KeyValue, key); i >= 0 {
		e := d.entries[i]
		return d.apply(splice(d.src, e.value[0], e.value[1], quoted), want)
	}
	if i := d.findHeader(unstable.Table, d.at("frappe"), 0); i >= 0 {
		return d.apply(splice(d.src, d.lastKeyEnd(i), d.lastKeyEnd(i), "version = "+quoted+"\n"), want)
	}
	if d.inline(d.at("frappe")) {
		return d.inlineErr("frappe")
	}
	block, err := d.render(map[string]any{"frappe": map[string]string{"version": v}}, 0)
	if err != nil {
		return err
	}
	first := d.at("apps")
	if d.prefix != nil {
		first = d.prefix
	}
	pos := len(d.src)
	if i := d.firstHeader(func(e entry) bool { return hasPrefix(e.path, first) }); i >= 0 {
		pos = d.leadStart(i)
	}
	return d.apply(insertBlock(d.src, pos, block), want)
}

// AddSite appends a [[sites]] element after the last one's block.
func (d *Doc) AddSite(site SiteConfig) error {
	if d.siteIndex(site.Name) >= 0 {
		return d.usage("site %q is already in [[sites]]", site.Name)
	}
	if d.inline(d.at("sites")) {
		return d.inlineErr(site.Name)
	}
	block, err := d.render(map[string]any{"sites": []SiteConfig{site}}, 0)
	if err != nil {
		return err
	}
	pos := d.regionEnd()
	if i := d.lastHeader(func(e entry) bool {
		return e.kind == unstable.ArrayTable && slices.Equal(e.path, d.at("sites"))
	}); i >= 0 {
		pos = d.blockEnd(i)
	}
	want := d.cloneConfig()
	want.Sites = append(want.Sites, site)
	return d.apply(insertBlock(d.src, pos, block), want)
}

// RemoveSite removes the [[sites]] element named name with its subtables.
func (d *Doc) RemoveSite(name string) error {
	n := d.siteIndex(name)
	if n < 0 {
		return d.usage("site %q is not in [[sites]]", name)
	}
	if d.inline(d.at("sites")) {
		return d.inlineErr(name)
	}
	i := d.findHeader(unstable.ArrayTable, d.at("sites"), n)
	if i < 0 {
		return d.inlineErr(name)
	}
	want := d.cloneConfig()
	want.Sites = slices.Delete(want.Sites, n, n+1)
	return d.apply(removeSpan(d.src, d.leadStart(i), d.blockEnd(i)), want)
}

// SetDefaultSite makes the site named name the default: it sets default =
// true on that [[sites]] element and removes the key from the others.
func (d *Doc) SetDefaultSite(name string) error {
	n := d.siteIndex(name)
	if n < 0 {
		return d.usage("site %q is not in [[sites]]", name)
	}
	if d.inline(d.at("sites")) {
		return d.inlineErr(name)
	}
	want := d.cloneConfig()
	var edits []span
	for i := range want.Sites {
		head := d.findHeader(unstable.ArrayTable, d.at("sites"), i)
		if head < 0 {
			return d.inlineErr(name)
		}
		key := d.siteKey(head, "default")
		switch {
		case i == n && key >= 0 && d.cfg.Sites[i].DefaultSite:
		case i == n && key >= 0:
			e := d.entries[key]
			edits = append(edits, span{e.value[0], e.value[1], "true"})
		case i == n:
			at := d.lastKeyEnd(head)
			edits = append(edits, span{at, at, "default = true\n"})
		case key >= 0:
			e := d.entries[key]
			edits = append(edits, span{e.start, e.end, ""})
		}
		want.Sites[i].DefaultSite = i == n
	}
	return d.apply(spliceAll(d.src, edits), want)
}

// SetSiteApps replaces the apps list of the [[sites]] element named name.
// An empty list removes the key.
func (d *Doc) SetSiteApps(name string, apps []string) error {
	n := d.siteIndex(name)
	if n < 0 {
		return d.usage("site %q is not in [[sites]]", name)
	}
	if d.inline(d.at("sites")) {
		return d.inlineErr(name)
	}
	head := d.findHeader(unstable.ArrayTable, d.at("sites"), n)
	if head < 0 {
		return d.inlineErr(name)
	}
	want := d.cloneConfig()
	want.Sites[n].Apps = nil
	if len(apps) > 0 {
		want.Sites[n].Apps = slices.Clone(apps)
	}
	var edit span
	key := d.siteKey(head, "apps")
	switch {
	case len(apps) == 0 && key < 0:
		return d.apply(d.src, want)
	case len(apps) == 0:
		_, end := d.arrayValue(key)
		edit = span{d.entries[key].start, lineEnd(d.src, end-1), ""}
	default:
		items := make([]string, len(apps))
		for i, a := range apps {
			q, err := quoteValue(a)
			if err != nil {
				return err
			}
			items[i] = q
		}
		list := "[" + strings.Join(items, ", ") + "]"
		if key >= 0 {
			from, to := d.arrayValue(key)
			edit = span{from, to, list}
		} else {
			at := d.lastKeyEnd(head)
			edit = span{at, at, "apps = " + list + "\n"}
		}
	}
	return d.apply(spliceAll(d.src, []span{edit}), want)
}

// siteKey returns the index of the key/value named key that sits directly
// under the [[sites]] header at index head, or -1.
func (d *Doc) siteKey(head int, key string) int {
	for j := head + 1; j < len(d.entries) && !isHeader(d.entries[j]); j++ {
		if e := d.entries[j]; e.kind == unstable.KeyValue && len(e.path) > 0 && e.path[len(e.path)-1] == key &&
			len(e.path) == len(d.entries[head].path)+1 {
			return j
		}
	}
	return -1
}

// arrayValue returns the byte span of the array value of key/value entry i.
// The parser reports no range for an array, so the span is scanned from the
// first '=' of the entry's line to the matching ']', skipping strings and
// comments.
func (d *Doc) arrayValue(i int) (from, to int) {
	e := d.entries[i]
	from = e.start + bytes.IndexByte(d.src[e.start:], '=') + 1
	for d.src[from] == ' ' || d.src[from] == '\t' {
		from++
	}
	depth, quote := 0, byte(0)
	for to = from; to < len(d.src); to++ {
		c := d.src[to]
		switch {
		case quote != 0:
			if c == '\\' && quote == '"' {
				to++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#':
			to = lineEnd(d.src, to) - 1
		case c == '[':
			depth++
		case c == ']':
			if depth--; depth == 0 {
				return from, to + 1
			}
		}
	}
	return from, len(d.src)
}

// span replaces src[from:to] with text.
type span struct {
	from, to int
	text     string
}

// spliceAll applies non-overlapping spans, in any order.
func spliceAll(src []byte, spans []span) []byte {
	sorted := slices.Clone(spans)
	slices.SortFunc(sorted, func(a, b span) int { return b.from - a.from })
	for _, s := range sorted {
		text := s.text
		if s.from == s.to && s.from > 0 && src[s.from-1] != '\n' {
			text = "\n" + text
		}
		src = splice(src, s.from, s.to, text)
	}
	return src
}

// apply keeps src only when it decodes, validates and equals want.
func (d *Doc) apply(src []byte, want Config) error {
	next := &Doc{path: d.path, file: d.file, prefix: d.prefix}
	if err := next.load(src); err != nil {
		return err
	}
	if err := Validate(next.cfg); err != nil {
		return err
	}
	got, gerr := Encode(normalize(next.cfg))
	exp, eerr := Encode(normalize(want))
	if err := errors.Join(gerr, eerr); err != nil {
		return err
	}
	if !bytes.Equal(got, exp) {
		return errs.Failure(errs.CodeConfig, d.file+": the edit would change more than asked; nothing changed",
			errors.New("decoded config differs from the expected one"))
	}
	*d = *next
	return nil
}

// normalize drops empty apps and sites, which decode as absent.
func normalize(c Config) Config {
	if len(c.Apps) == 0 {
		c.Apps = nil
	}
	if len(c.Sites) == 0 {
		c.Sites = nil
	}
	return c
}

func (d *Doc) cloneConfig() Config {
	c := d.cfg
	c.Apps = make(map[string]AppSettings, len(d.cfg.Apps)+1)
	for k, v := range d.cfg.Apps {
		c.Apps[k] = v
	}
	c.Sites = slices.Clone(d.cfg.Sites)
	return c
}

func (d *Doc) siteIndex(name string) int {
	return slices.IndexFunc(d.cfg.Sites, func(s SiteConfig) bool { return s.Name == name })
}

func (d *Doc) usage(format string, args ...any) error {
	return errs.Usage(errs.CodeConfig, d.file+": "+fmt.Sprintf(format, args...))
}

func (d *Doc) inlineErr(name string) error {
	return d.usage("%s is written as an inline table; edit it by hand", name)
}

// at returns the full path of a weg key in this layout.
func (d *Doc) at(keys ...string) []string {
	return append(slices.Clone(d.prefix), keys...)
}

// inline reports whether a key/value outside path's own header defines
// path, a parent of it or a child of it: an inline table, a dotted key, or a
// key under a bare parent table. Such definitions are not edited.
func (d *Doc) inline(path []string) bool {
	return slices.ContainsFunc(d.entries, func(e entry) bool {
		return e.kind == unstable.KeyValue && !hasPrefix(e.table, path) &&
			(hasPrefix(e.path, path) || hasPrefix(path, e.path))
	})
}

func (d *Doc) findEntry(kind unstable.Kind, path []string) int {
	return slices.IndexFunc(d.entries, func(e entry) bool { return e.kind == kind && slices.Equal(e.path, path) })
}

// findHeader returns the index of the nth header of kind at path, or -1.
func (d *Doc) findHeader(kind unstable.Kind, path []string, nth int) int {
	for i, e := range d.entries {
		if e.kind != kind || !slices.Equal(e.path, path) {
			continue
		}
		if nth == 0 {
			return i
		}
		nth--
	}
	return -1
}

func (d *Doc) firstHeader(match func(entry) bool) int {
	return slices.IndexFunc(d.entries, func(e entry) bool { return isHeader(e) && match(e) })
}

func (d *Doc) lastHeader(match func(entry) bool) int {
	for i := len(d.entries) - 1; i >= 0; i-- {
		if isHeader(d.entries[i]) && match(d.entries[i]) {
			return i
		}
	}
	return -1
}

// regionEnd is where a new top-level block goes when none of its kind
// exists: the end of the file, or the end of the last [tool.weg] block.
func (d *Doc) regionEnd() int {
	if d.prefix == nil {
		return len(d.src)
	}
	if i := d.lastHeader(func(e entry) bool { return hasPrefix(e.path, d.prefix) }); i >= 0 {
		return d.blockEnd(i)
	}
	return len(d.src)
}

// blockEnd returns the end of the block that header i opens. The block runs
// to the next header that is not its child, less the comment lines directly
// above that header, which belong to it.
func (d *Doc) blockEnd(i int) int {
	next := len(d.entries)
	for j := i + 1; j < len(d.entries); j++ {
		e := d.entries[j]
		if isHeader(e) && (len(e.path) <= len(d.entries[i].path) || !hasPrefix(e.path, d.entries[i].path)) {
			next = j
			break
		}
	}
	last := next - 1
	if next < len(d.entries) {
		for last > i && d.entries[last].kind == unstable.Comment && d.entries[last].end == d.entries[last+1].start {
			last--
		}
	}
	return d.entries[last].end
}

// leadStart returns the start of header i's leading comment lines: the
// comments directly above it with no blank line between.
func (d *Doc) leadStart(i int) int {
	for i > 0 && d.entries[i-1].kind == unstable.Comment && d.entries[i-1].end == d.entries[i].start {
		i--
	}
	return d.entries[i].start
}

// lastKeyEnd returns the end of the last key/value directly under header i,
// or of the header line when it has none.
func (d *Doc) lastKeyEnd(i int) int {
	end := d.entries[i].end
	for _, e := range d.entries[i+1:] {
		if isHeader(e) {
			break
		}
		if e.kind == unstable.KeyValue {
			end = e.end
		}
	}
	return end
}

// render encodes v as TOML blocks without indentation, drops its first
// skip lines (empty parent headers) and moves headers under the prefix.
func (d *Doc) render(v any, skip int) (string, error) {
	var buf bytes.Buffer
	enc := toml.NewEncoder(&buf)
	enc.Indent = ""
	if err := enc.Encode(v); err != nil {
		return "", errs.Failure(errs.CodeConfig, "encode "+d.file, err)
	}
	lines := strings.SplitAfter(buf.String(), "\n")[skip:]
	if d.prefix != nil {
		dotted := strings.Join(d.prefix, ".") + "."
		for i, line := range lines {
			switch {
			case strings.HasPrefix(line, "[["):
				lines[i] = "[[" + dotted + line[2:]
			case strings.HasPrefix(line, "["):
				lines[i] = "[" + dotted + line[1:]
			}
		}
	}
	return strings.Join(lines, ""), nil
}

// quoteValue renders s as a TOML string value.
func quoteValue(s string) (string, error) {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(map[string]string{"v": s}); err != nil {
		return "", errs.Failure(errs.CodeConfig, "encode a string", err)
	}
	return strings.TrimSuffix(strings.TrimPrefix(buf.String(), "v = "), "\n"), nil
}

// scan lists src's top-level expressions with their line spans.
func scan(src []byte) ([]entry, error) {
	p := unstable.Parser{KeepComments: true}
	p.Reset(src)
	var (
		entries []entry
		table   []string
	)
	for p.NextExpression() {
		e := describe(src, p.Expression(), table)
		if isHeader(e) {
			table = e.path
		}
		entries = append(entries, e)
	}
	if err := p.Error(); err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	return entries, nil
}

func describe(src []byte, n *unstable.Node, table []string) entry {
	e := entry{kind: n.Kind, start: len(src)}
	var keys []string
	cover := func(r unstable.Range) {
		if r.Length == 0 {
			return // headers and arrays carry no range of their own
		}
		e.start = min(e.start, int(r.Offset))
		e.end = max(e.end, int(r.Offset+r.Length))
	}
	if n.Kind != unstable.Comment {
		for it := n.Key(); it.Next(); {
			keys = append(keys, string(it.Node().Data))
			cover(it.Node().Raw)
		}
	}
	cover(n.Raw)
	if n.Kind == unstable.KeyValue {
		v := n.Value().Raw
		e.value = [2]int{int(v.Offset), int(v.Offset + v.Length)}
		e.table = table
		keys = append(slices.Clone(table), keys...)
	}
	if t := n.Next(); t != nil && t.Kind == unstable.Comment {
		cover(t.Raw)
	}
	e.path = keys
	e.start = lineStart(src, e.start)
	e.end = lineEnd(src, e.end)
	return e
}

func isHeader(e entry) bool {
	return e.kind == unstable.Table || e.kind == unstable.ArrayTable
}

func hasPrefix(path, prefix []string) bool {
	return len(path) >= len(prefix) && slices.Equal(path[:len(prefix)], prefix)
}

func lineStart(src []byte, off int) int {
	return bytes.LastIndexByte(src[:off], '\n') + 1
}

func lineEnd(src []byte, off int) int {
	if i := bytes.IndexByte(src[off:], '\n'); i >= 0 {
		return off + i + 1
	}
	return len(src)
}

// blankAt reports whether the line starting at off is blank.
func blankAt(src []byte, off int) bool {
	return off < len(src) && len(bytes.TrimSpace(src[off:lineEnd(src, off)])) == 0
}

// blankBefore reports whether the line ending at off is blank.
func blankBefore(src []byte, off int) bool {
	return off > 0 && blankAt(src, lineStart(src, off-1))
}

func splice(src []byte, from, to int, text string) []byte {
	out := make([]byte, 0, len(src)+len(text))
	out = append(out, src[:from]...)
	out = append(out, text...)
	return append(out, src[to:]...)
}

// insertBlock inserts block at the line start pos, keeping one blank line
// between it and its neighbours.
func insertBlock(src []byte, pos int, block string) []byte {
	if pos == len(src) && pos > 0 && src[pos-1] != '\n' {
		block = "\n" + block
	}
	if pos > 0 && !blankBefore(src, pos) {
		block = "\n" + block
	}
	if pos < len(src) && !blankAt(src, pos) {
		block += "\n"
	}
	return splice(src, pos, pos, block)
}

// removeSpan removes the lines [from, to) and one adjacent blank line: the
// one after, or at the end of the file the one before.
func removeSpan(src []byte, from, to int) []byte {
	switch {
	case blankAt(src, to):
		to = lineEnd(src, to)
	case to == len(src) && blankBefore(src, from):
		from = lineStart(src, from-1)
	}
	return splice(src, from, to, "")
}
