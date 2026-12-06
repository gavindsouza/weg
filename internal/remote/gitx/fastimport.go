/*
Copyright © 2025 Gavin <me@gavv.in>

The writer that records a history replay as one git fast-import stream.
*/

package gitx

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

// commitConfig names the config keys that change what git commit records.
const commitConfig = `^(commit\.cleanup|core\.commentchar|core\.commentstring|i18n\.commitencoding|core\.filemode)$`

// autoComment is the order in which git picks core.commentChar=auto's
// comment character.
const autoComment = "#;@!$%^&|:"

const (
	modeExecutable = 0o100755
	modeGitlink    = 0o160000
)

// FastImport records replayed commits as one git fast-import stream on a
// scratch ref under refs/weg/, so the export's branch, index and working
// tree are left alone while it runs. Its first Commit reads what git commit
// would have read (the config, the committer and the start tree); the
// process starts at the first Commit that changes something.
type FastImport struct {
	git   Git
	dir   string
	start string
	ref   string

	// In ref mode (FastImportRef) the replay ends on target, not HEAD.
	target    string
	refExists bool   // target must be at start, rather than absent, to move
	tip       string // the replayed tip once End has run
	ended     bool   // End has run and Publish has not

	ready   bool // the first Commit has read the config and the start tree
	started bool // fast-import is running, or ran
	closed  bool // no more commits are taken
	commits int  // commits made in the stream

	prefix    string // dir inside the work tree, "" or ending in "/"
	cfg       config
	committer ident
	authors   map[string]ident

	cur  map[string]entry // the tip's files under dir
	dirs map[string]int   // files in cur below each directory

	final   map[string][]byte // the last bytes written to each path still present
	written map[string]bool   // every path a commit wrote
	touched map[string]bool   // every path a commit wrote or removed

	stream run.Stream
	w      *bufio.Writer
}

// config is the commit-affecting config the export's git commit ran under.
type config struct {
	cleanup  string
	comment  string // the comment string; "" with auto picks one per message
	encoding string
	filemode bool
}

// ident is an ident line split from its raw date.
type ident struct{ who, date string }

// entry is a file in the replayed tree: its mode and the sha256 of its bytes.
type entry struct {
	mode uint32
	sum  [32]byte
}

// FastImport records replayed commits for the export at dir on top of start
// ("" for an unborn branch) in one git fast-import stream.
func (g Git) FastImport(dir, start string) *FastImport {
	return &FastImport{
		git: g, dir: dir, start: start,
		ref:     "refs/weg/replay/" + strconv.Itoa(os.Getpid()),
		authors: map[string]ident{},
		cur:     map[string]entry{}, dirs: map[string]int{},
		final: map[string][]byte{}, written: map[string]bool{}, touched: map[string]bool{},
	}
}

// Commit adds c to the stream and reports whether it made a commit: none
// when c leaves every path as it was. A refused or failed commit changes
// nothing the next Commit sees.
func (f *FastImport) Commit(ctx context.Context, c ReplayCommit) (bool, error) {
	if f.closed {
		return false, errs.Failure(errs.CodeFailure, "the fast-import replay has already ended", nil)
	}
	if !f.ready {
		if err := f.init(ctx); err != nil {
			return false, err
		}
		f.ready = true
	}
	removed, files, err := f.check(c)
	if err != nil {
		return false, err
	}
	writes := append(slices.Clip(c.Writes), c.State...)
	undo := map[string]*entry{}
	made, err := f.apply(c.Removed, writes, files, undo)
	if err == nil && made {
		err = f.emit(ctx, c, removed, files)
	}
	if err != nil {
		f.rollback(undo)
		return false, fmt.Errorf("replay %s: %w", c.Label, err)
	}
	f.record(c.Removed, writes)
	if made {
		f.commits++
	}
	return made, nil
}

// Abort ends the stream with done, so fast-import exits cleanly instead of
// writing a crash report, and deletes the scratch ref. It never touches
// HEAD, the index or the working tree, and a second call does nothing.
func (f *FastImport) Abort(ctx context.Context) error {
	f.closed, f.ended = true, false
	if f.stream != nil {
		_, _ = f.w.WriteString("done\n")
		_ = f.w.Flush()
		// A failed exit is already reported by the Commit that saw it.
		_ = f.stream.Close()
		f.stream = nil
	}
	if !f.started {
		return nil
	}
	f.started = false
	return f.git.Run(ctx, f.dir, "update-ref", "-d", f.ref)
}

// init reads what git commit reads before its first commit.
func (f *FastImport) init(ctx context.Context) error {
	if f.start != "" {
		if err := checkRev(f.start); err != nil {
			return err
		}
	}
	steps := []func(context.Context) error{f.readPrefix, f.readConfig, f.readCommitter, f.readStartTree}
	for _, step := range steps {
		if err := step(ctx); err != nil {
			return err
		}
	}
	return nil
}

// readPrefix reads where dir lies in the work tree: stream paths start at
// its top.
func (f *FastImport) readPrefix(ctx context.Context) error {
	out, err := f.git.Output(ctx, f.dir, "rev-parse", "--show-prefix")
	if err != nil {
		return err
	}
	// It prints an empty line at the top of the work tree.
	f.prefix = strings.TrimSuffix(string(out), "\n")
	return nil
}

// readConfig reads the commit-affecting config, in config order so the last
// value wins as it does for git. git config exits 1 when none is set.
func (f *FastImport) readConfig(ctx context.Context) error {
	out, err := f.git.Output(ctx, f.dir, "config", "-z", "--get-regexp", commitConfig)
	if exit, ok := errors.AsType[*run.ExitError](err); err != nil && (!ok || exit.Code != 1) {
		return err
	}
	f.cfg = config{comment: "#", filemode: true}
	for item := range strings.SplitSeq(string(out), "\x00") {
		if item == "" {
			continue
		}
		// A key set without "= value" comes back without the newline.
		key, value, hasValue := strings.Cut(item, "\n")
		if err := f.cfg.set(key, value, hasValue); err != nil {
			return err
		}
	}
	return nil
}

func (c *config) set(key, value string, hasValue bool) error {
	switch key {
	case "commit.cleanup":
		c.cleanup = value
	case "core.commentchar", "core.commentstring":
		if value == "" {
			return errs.Failure(errs.CodeConfig, key+" must have at least one character", nil)
		}
		c.comment = value
		if strings.EqualFold(value, "auto") {
			c.comment = ""
		}
	case "i18n.commitencoding":
		c.encoding = value
	case "core.filemode":
		b, ok := parseBool(value, hasValue)
		if !ok {
			return errs.Failure(errs.CodeConfig, fmt.Sprintf("bad boolean config value %q for core.filemode", value), nil)
		}
		c.filemode = b
	}
	return nil
}

// parseBool reads a boolean config value as git does: a key with no value
// is true, an empty one false.
func parseBool(value string, hasValue bool) (bool, bool) {
	if !hasValue {
		return true, true
	}
	switch strings.ToLower(value) {
	case "true", "yes", "on":
		return true, true
	case "false", "no", "off", "":
		return false, true
	}
	n, err := strconv.Atoi(value)
	return n != 0, err == nil
}

// readCommitter reads the committer git commit would record. Its date is
// used only for commits without a date.
func (f *FastImport) readCommitter(ctx context.Context) error {
	out, err := f.git.Output(ctx, f.dir, "var", "GIT_COMMITTER_IDENT")
	if err != nil {
		return err
	}
	f.committer, err = parseIdent(out)
	return err
}

// parseIdent splits git var's ident line after its last '>'.
func parseIdent(out []byte) (ident, error) {
	line := strings.TrimRight(string(out), "\n")
	end := strings.LastIndexByte(line, '>')
	if end < 0 {
		return ident{}, errs.Failure(errs.CodeGit, fmt.Sprintf("git var printed no ident: %q", line), nil)
	}
	return ident{who: line[:end+1], date: strings.TrimSpace(line[end+1:])}, nil
}

// readStartTree reads the mode and a hash of the bytes of every file under
// dir in the start commit, so a commit that changes nothing is skipped as
// git's staged check skipped it.
func (f *FastImport) readStartTree(ctx context.Context) error {
	if f.start == "" {
		return nil
	}
	out, err := f.git.ListTree(ctx, f.dir, f.start, false)
	if err != nil {
		return err
	}
	var paths, oids []string
	for rec := range strings.SplitSeq(string(out), "\x00") {
		if rec == "" {
			continue
		}
		meta, path, _ := strings.Cut(rec, "\t")
		fields := strings.Fields(meta)
		if len(fields) != 3 {
			return errs.Failure(errs.CodeGit, fmt.Sprintf("unexpected git ls-tree entry %q", rec), nil)
		}
		mode, err := strconv.ParseUint(fields[0], 8, 32)
		if err != nil {
			return errs.Failure(errs.CodeGit, fmt.Sprintf("unexpected git ls-tree mode in %q", rec), err)
		}
		f.set(path, entry{mode: uint32(mode)})
		if mode != modeGitlink {
			paths, oids = append(paths, path), append(oids, fields[2])
		}
	}
	return f.hashBlobs(ctx, paths, oids)
}

// hashBlobs reads the blobs oids with one git cat-file and stores the hash
// of each in cur at its path.
func (f *FastImport) hashBlobs(ctx context.Context, paths, oids []string) error {
	if len(oids) == 0 {
		return nil
	}
	out, err := f.git.Input(ctx, f.dir, strings.NewReader(strings.Join(oids, "\n")+"\n"), "cat-file", "--batch")
	if err != nil {
		return err
	}
	for i, path := range paths {
		header, rest, _ := bytes.Cut(out, []byte("\n"))
		fields := strings.Fields(string(header))
		size := -1
		if len(fields) == 3 && fields[0] == oids[i] {
			size, _ = strconv.Atoi(fields[2])
		}
		if size < 0 || len(rest) < size+1 {
			return errs.Failure(errs.CodeGit, fmt.Sprintf("git cat-file could not read %s (%s)", path, header), nil)
		}
		e := f.cur[path]
		e.sum = sha256.Sum256(rest[:size])
		f.cur[path] = e
		out = rest[size+1:]
	}
	return nil
}

// check refuses a commit git could not record, before
// anything changes, and returns its quoted removals and files: its Writes,
// then its State.
func (f *FastImport) check(c ReplayCommit) ([]string, []importFile, error) {
	removed := make([]string, len(c.Removed))
	for i, p := range c.Removed {
		q, err := f.quote(p)
		if err != nil {
			return nil, nil, err
		}
		removed[i] = q
	}
	files := make([]importFile, 0, len(c.Writes)+len(c.State))
	for i, w := range append(slices.Clip(c.Writes), c.State...) {
		if w.Mode != ModeFile {
			return nil, nil, errs.Failure(errs.CodeUnsafeArgument,
				fmt.Sprintf("refusing to write %s with mode %o: a replay writes only plain files", w.Path, w.Mode), nil)
		}
		quote := f.quote
		if i >= len(c.Writes) {
			quote = f.quoteState
		}
		q, err := quote(w.Path)
		if err != nil {
			return nil, nil, err
		}
		files = append(files, importFile{path: q, mode: ModeFile, data: w.Data})
	}
	return removed, files, nil
}

// quote checks that rel stays inside the export, outside its hidden
// directories, as the export's own path check does, and quotes it with
// dir's prefix for the stream.
func (f *FastImport) quote(rel string) (string, error) {
	first, _, _ := strings.Cut(rel, "/")
	if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || strings.HasPrefix(first, ".") {
		return "", errs.Failure(errs.CodeUnsafeArgument,
			fmt.Sprintf("refusing export path %q: it is not a file inside the export", rel), nil)
	}
	return quotePath(f.prefix + rel)
}

// quoteState checks that rel names a file inside StateDir, and quotes it
// with dir's prefix for the stream.
func (f *FastImport) quoteState(rel string) (string, error) {
	rest, ok := strings.CutPrefix(rel, StateDir+"/")
	if !ok || rest == "" || !filepath.IsLocal(rel) || filepath.Clean(rel) != rel {
		return "", errs.Failure(errs.CodeUnsafeArgument,
			fmt.Sprintf("refusing state path %q: it is not a file inside %s", rel, StateDir), nil)
	}
	return quotePath(f.prefix + rel)
}

// apply applies a commit's removals, then its writes, to cur, saving each
// path's earlier entry in undo, sets each file's mode, and reports whether
// any path's presence, mode or bytes changed. It refuses a commit that turns
// a file of the tip into a directory, which git commit --only cannot record.
func (f *FastImport) apply(
	removed []string, writes []FileWrite, files []importFile, undo map[string]*entry,
) (bool, error) {
	for _, p := range removed {
		if err := f.remove(p, undo); err != nil {
			return false, err
		}
	}
	for i, w := range writes {
		if err := f.write(w, &files[i], undo); err != nil {
			return false, err
		}
	}
	// git commit --only lists a removed file of the tip among its paths and
	// fails to add it once a write in the same commit made it a directory.
	for _, p := range removed {
		if undo[p] != nil && f.dirs[p] > 0 {
			return false, refusal(p, "a file cannot become a directory within one commit")
		}
	}
	for p, old := range undo {
		if now, ok := f.cur[p]; old == nil || !ok || now != *old {
			return true, nil
		}
	}
	return false, nil
}

// remove removes p from cur. git rm without -r refuses a directory.
func (f *FastImport) remove(p string, undo map[string]*entry) error {
	if f.dirs[p] > 0 {
		return refusal(p, "it is a directory")
	}
	if _, ok := f.cur[p]; ok {
		f.save(undo, p)
		f.del(p)
	}
	return nil
}

// write puts w in cur with file's mode, which it sets. Writing the file
// fails where a directory, or a file above it, is in the way.
func (f *FastImport) write(w FileWrite, file *importFile, undo map[string]*entry) error {
	old, ok := f.cur[w.Path]
	if f.dirs[w.Path] > 0 || old.mode == modeGitlink {
		return refusal(w.Path, "it is a directory")
	}
	if parent := f.fileAbove(w.Path); parent != "" {
		return refusal(w.Path, parent+" is a file")
	}
	// Without core.filemode, git add keeps an executable file's mode.
	if ok && !f.cfg.filemode && old.mode == modeExecutable {
		file.mode = modeExecutable
	}
	f.save(undo, w.Path)
	f.set(w.Path, entry{mode: file.mode, sum: sha256.Sum256(w.Data)})
	return nil
}

func refusal(path, why string) error {
	return errs.Failure(errs.CodeFailure, fmt.Sprintf("cannot replay %s: %s", path, why), nil)
}

// fileAbove returns the first parent directory of p that is a file in cur.
func (f *FastImport) fileAbove(p string) string {
	for i := range len(p) {
		if p[i] == '/' {
			if _, ok := f.cur[p[:i]]; ok {
				return p[:i]
			}
		}
	}
	return ""
}

// save keeps p's entry in undo the first time p changes in a commit; nil
// means p was absent.
func (f *FastImport) save(undo map[string]*entry, p string) {
	if _, ok := undo[p]; ok {
		return
	}
	undo[p] = nil
	if e, ok := f.cur[p]; ok {
		undo[p] = &e
	}
}

// rollback puts back the entries apply changed.
func (f *FastImport) rollback(undo map[string]*entry) {
	for p, old := range undo {
		if old == nil {
			f.del(p)
		} else {
			f.set(p, *old)
		}
	}
}

// set puts e at p, counting p in its parent directories when it is new.
func (f *FastImport) set(p string, e entry) {
	if _, ok := f.cur[p]; !ok {
		f.countParents(p, 1)
	}
	f.cur[p] = e
}

// del removes p, if present.
func (f *FastImport) del(p string) {
	if _, ok := f.cur[p]; ok {
		f.countParents(p, -1)
		delete(f.cur, p)
	}
}

func (f *FastImport) countParents(p string, n int) {
	for i := range len(p) {
		if p[i] == '/' {
			f.dirs[p[:i]] += n
		}
	}
}

// record notes the paths a commit wrote and removed, made or not.
func (f *FastImport) record(removed []string, writes []FileWrite) {
	for _, p := range removed {
		f.touched[p] = true
		delete(f.final, p)
	}
	for _, w := range writes {
		f.touched[w.Path], f.written[w.Path] = true, true
		f.final[w.Path] = w.Data
	}
}

// emit writes c to the stream as git commit would have recorded it,
// starting fast-import on the first commit.
func (f *FastImport) emit(ctx context.Context, c ReplayCommit, removed []string, files []importFile) error {
	author, err := f.author(ctx, c.Author)
	if err != nil {
		return err
	}
	authorDate, committerDate := author.date, f.committer.date
	if c.Date != "" {
		if authorDate, err = rawDate(c.Date); err != nil {
			return err
		}
		committerDate = authorDate
	}
	comment := f.cfg.comment
	if comment == "" {
		if comment, err = pickComment(c.Message); err != nil {
			return err
		}
	}
	msg, err := cleanMessage(c.Message, f.cfg.cleanup, comment)
	if err != nil {
		return err
	}
	if err := f.open(ctx); err != nil {
		return err
	}
	writeCommit(f.w, f.ref, author.who+" "+authorDate, f.committer.who+" "+committerDate,
		f.cfg.encoding, msg, removed, files)
	return f.flush()
}

// author returns the author git commit --author=s would record, normalised
// by git itself; "" is the configured author.
func (f *FastImport) author(ctx context.Context, s string) (ident, error) {
	if a, ok := f.authors[s]; ok {
		return a, nil
	}
	var env []string
	if s != "" {
		name, email, ok := splitIdent(s)
		if !ok {
			return ident{}, errs.Failure(errs.CodeFailure,
				fmt.Sprintf("invalid author %q: it must be \"Name <email>\"", s), nil)
		}
		env = []string{"GIT_AUTHOR_NAME=" + name, "GIT_AUTHOR_EMAIL=" + email}
	}
	out, err := f.git.outputEnv(ctx, f.dir, env, "var", "GIT_AUTHOR_IDENT")
	if err != nil {
		return ident{}, err
	}
	a, err := parseIdent(out)
	if err == nil {
		f.authors[s] = a
	}
	return a, err
}

// pickComment is git's comment character under core.commentChar=auto: the
// first candidate that starts no line of msg.
func pickComment(msg string) (string, error) {
	if !strings.Contains(msg, autoComment[:1]) {
		return autoComment[:1], nil
	}
	used := map[byte]bool{msg[0]: true}
	for i := 1; i < len(msg); i++ {
		if msg[i-1] == '\n' || msg[i-1] == '\r' {
			used[msg[i]] = true
		}
	}
	for i := range len(autoComment) {
		if !used[autoComment[i]] {
			return autoComment[i : i+1], nil
		}
	}
	return "", errs.Failure(errs.CodeFailure,
		"unable to select a comment character that is not used in the commit message", nil)
}

// open starts fast-import on first use, pointing the scratch ref at start.
func (f *FastImport) open(ctx context.Context) error {
	if f.stream != nil {
		return nil
	}
	s, err := f.git.r.Stream(ctx, f.git.cmd(f.dir, "fast-import", "--done", "--quiet", "--force", "--date-format=raw"))
	if err != nil {
		return errs.Failure(errs.CodeGit, "git fast-import failed to start", err)
	}
	f.stream, f.w, f.started = s, bufio.NewWriter(s), true
	writeReset(f.w, f.ref, f.start)
	return nil
}

// flush sends the buffered stream. A write fails once fast-import has
// exited; its exit status and output are then the error.
func (f *FastImport) flush() error {
	err := f.w.Flush()
	if err == nil {
		return nil
	}
	closeErr := f.stream.Close()
	f.stream, f.closed = nil, true
	var stderr string
	if exit, ok := errors.AsType[*run.ExitError](closeErr); ok {
		stderr = string(exit.Stderr)
	}
	return failure([]string{"fast-import"}, stderr, errors.Join(err, closeErr))
}
