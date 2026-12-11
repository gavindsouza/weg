/*
Copyright © 2025 Gavin <me@gavv.in>

Streaming history builder: replays staged Version JSONL in chronological order,
forward-reconstructing each entity's state and yielding one commit per version.
The JSONL is read twice (a planning pass, then the replay). Memory holds the
live entity states and the diffs kept to rebuild a document's starting state
backwards from its end state: every document's on a clone, and on a pull those
of the few documents missing from the committed export.
*/

package history

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/site"
)

// ReconstructedCommit is one git commit's worth of reconstructed state, yielded
// by StreamHistory for the caller to write and commit.
type ReconstructedCommit struct {
	FilePath    string         // relative path to write; "" when the commit only removes files
	Content     map[string]any // the whole file's reconstructed state at this point
	Removed     []string       // relative paths the commit removes (a replayed deletion)
	Author      string         // "Full Name <email>" for git --author
	Timestamp   string         // Version.creation as recorded (naive site time)
	When        time.Time      // Timestamp in the site's time zone; zero if unparseable
	Message     string         // conventional-commit message
	VersionName string         // source Version (or Deleted Document) docname; "" for a creation commit
}

// HistoryOptions controls which Versions StreamHistory replays and what state
// each document starts from.
type HistoryOptions struct {
	// Window bounds the replayed Versions and carries the site's time zone.
	Window HistoryWindow

	// Baseline is the committed export the replay starts from: file path
	// (as Entity.FilePath) to file content, empty for a clone. Each
	// document's replay starts from its committed file or, if it has none,
	// from its end state with the window's changes undone: its current
	// state, or the Deleted Document data of a deletion that ends it. A
	// document created inside the window gets a creation commit by its
	// owner, and Versions of documents whose state the replay cannot start
	// from are counted instead of committed, so every commit holds whole
	// documents.
	Baseline map[string][]byte

	// Deletions are the site's Deleted Document rows inside the window
	// (FetchDeletions), oldest first. A deletion of a document the replay
	// holds at that point (committed, or written by an earlier replayed
	// commit) removes its file, or its row from a Custom Field / Property
	// Setter file, in a commit by the user who deleted it; any other
	// deletion is counted in HistoryResult.DeletionsUnexported. A row that
	// carries the deleted document's data (a clone's) lets the replay start
	// that document from it.
	Deletions []site.VersionRecord
}

// HistoryResult summarises a StreamHistory run.
type HistoryResult struct {
	SeenPaths     map[string]bool // file paths history wrote (for reconcile)
	OutsideWindow int             // Versions outside the window (already replayed by an earlier pull)
	Unexported    int             // Versions of documents outside the export (system generated, deleted unseen)
	Dropped       []string        // Versions and deletions whose data could not be parsed, one reason each

	// Unplaced names the deleted documents whose module could not be told:
	// their history is filed under the catch-all module.
	Unplaced []string

	// FieldTypesUnread names the doctypes whose field meta could not be
	// read, with the reason. Their Versions changed only name and
	// docstatus before each document's last commit (decode.go).
	FieldTypesUnread []string

	Deletions           int // deletions replayed as commits
	DeletionsUnexported int // deletions of documents the export did not hold
}

// StreamHistory merges the staged per-doctype JSONL and calls emit once per
// replayed version, in global chronological order, with the whole file's
// reconstructed state. customDoctypes gates DocType versions to
// confirmed-custom docnames; other tracked doctypes are customizations by
// nature and always included. users resolves author emails to names (may be nil).
//
// A document's last change in the replay is committed as the document is
// now (entities), so the trailing reconcile commit only carries what no
// Version explains (deletions, untracked fields). Custom Field and Property
// Setter Versions update their row in the per-DocType file.
//
// Versions of documents outside the export are counted, and a Version whose
// data cannot be parsed is dropped and named, in the result; the error return
// is reserved for I/O failures and emit errors. ctx bounds the reads of the
// field meta the replay decodes Version values by.
func (f *Fetcher) StreamHistory(
	ctx context.Context,
	tmpDir string,
	customDoctypes map[string]bool,
	entities []site.Entity,
	users func(emails []string) map[string]site.UserInfo,
	opts HistoryOptions,
	emit func(ReconstructedCommit) error,
) (*HistoryResult, error) {
	// Files outside [scope] modules are out of the replay's reach.
	baseline := f.scopedBaseline(opts.Baseline)
	h := newHistoryIndex(entities, baseline)
	h.scope = f.scope()
	h.addDeletions(opts.Deletions, func(def site.EntityDef, doc map[string]any) string {
		return f.placeModule(ctx, def, doc)
	})
	w := f.newHistoryWalker(tmpDir, customDoctypes, h, opts)

	// Pass 1: plan the replay.
	plan := newReplayPlan(h)
	if _, err := w.walk(plan.observe); err != nil {
		return nil, err
	}

	// Pass 2: replay, reading the recorded values by the site's field meta.
	r := newHistoryReplay(h, baseline, plan, ownerInfo(users, plan.owners), emit)
	r.decoders = func(doctype string) decoder { return f.decoderOf(ctx, doctype) }
	stats, err := w.walk(r.replay)
	res := r.finish(stats)
	res.FieldTypesUnread = f.metaUnread
	return res, err
}

// newHistoryWalker builds the walker of a run. It also replays a creation
// for each document new in the window and skips the changes of a document
// it cannot start from up to its last deletion.
func (f *Fetcher) newHistoryWalker(
	tmpDir string, customDoctypes map[string]bool, h *historyIndex, opts HistoryOptions,
) *historyWalker {
	lastDeletion := lastDeletions(opts.Deletions)
	return &historyWalker{
		f:              f,
		tmpDir:         tmpDir,
		customDoctypes: customDoctypes,
		index:          h,
		window:         opts.Window,
		deletions:      opts.Deletions,
		synthetic:      h.creations(opts.Window, lastDeletion),
		skipUntil:      h.unknownBeforeDeletion(lastDeletion),
	}
}

// replayPlan is what the planning pass learns: each document's last change,
// the owners to resolve, the lifecycles with an insert Version, and the
// changes needed to rebuild each lifecycle's starting state backwards from
// its end state.
type replayPlan struct {
	index  *historyIndex
	last   map[string]string            // unit -> id of its last event
	undo   map[segment][]map[string]any // lifecycle -> diffs to undo, oldest first
	owners map[string]bool              // owner emails seen
	// inserted marks the lifecycles with an insert Version. That Version is
	// their create commit, so the one synthesized from the document's
	// creation (which comes before it, as Frappe writes the Version after
	// inserting the document) is dropped.
	inserted map[segment]bool
}

func newReplayPlan(h *historyIndex) *replayPlan {
	return &replayPlan{
		index:    h,
		last:     make(map[string]string),
		undo:     make(map[segment][]map[string]any),
		owners:   make(map[string]bool),
		inserted: make(map[segment]bool),
	}
}

// observe records one event of the planning pass. It never fails; the error
// is the walker's callback signature.
func (p *replayPlan) observe(ev historyEvent) error {
	seg := ev.ref.segment()
	p.last[ev.ref.unit] = ev.id()
	if ev.rec.Owner != "" {
		p.owners[ev.rec.Owner] = true
	}
	if ev.isInsertVersion() {
		p.inserted[seg] = true
	}
	if !ev.deleted && !ev.created && !p.index.startsCommitted(ev.ref) {
		p.undo[seg] = append(p.undo[seg], ev.data)
	}
	return nil
}

// ownerInfo resolves the owners' emails, sorted, through users. It returns an
// empty map when there is no resolver, no owner, or no answer.
func ownerInfo(
	users func(emails []string) map[string]site.UserInfo, owners map[string]bool,
) map[string]site.UserInfo {
	if users == nil || len(owners) == 0 {
		return map[string]site.UserInfo{}
	}
	emails := make([]string, 0, len(owners))
	for o := range owners {
		emails = append(emails, o)
	}
	sort.Strings(emails)
	if u := users(emails); u != nil {
		return u
	}
	return map[string]site.UserInfo{}
}

// historyReplay is the replay pass: it applies each event to the file state
// it holds and emits one commit per change or deletion.
type historyReplay struct {
	deletionReplay

	last     map[string]string            // from the plan: unit -> id of its last event
	undo     map[segment][]map[string]any // from the plan: diffs to undo
	inserted map[segment]bool             // from the plan: lifecycles with an insert Version

	// decoders reads the Version values of a doctype's fields.
	decoders func(doctype string) decoder

	// unknownStart counts changes to documents in a lifecycle whose end
	// state the replay does not know (deleted again with no data), so it
	// has no whole document to commit them on.
	unknownStart int
}

func newHistoryReplay(
	h *historyIndex, baseline map[string][]byte, plan *replayPlan,
	userInfo map[string]site.UserInfo, emit func(ReconstructedCommit) error,
) *historyReplay {
	// present holds the export paths the replay has at this point: the
	// committed ones, plus those written and not removed since. removed
	// holds the files a replayed deletion took away.
	present := make(map[string]bool, len(baseline))
	for p := range baseline {
		present[p] = true
	}
	return &historyReplay{
		deletionReplay: deletionReplay{
			h:        h,
			files:    make(map[string]map[string]any),
			present:  present,
			removed:  make(map[string]bool),
			result:   &HistoryResult{SeenPaths: make(map[string]bool)},
			userInfo: userInfo,
			emit:     emit,
		},
		last:     plan.last,
		undo:     plan.undo,
		inserted: plan.inserted,
	}
}

// replay applies one event and emits its commit.
func (r *historyReplay) replay(ev historyEvent) error {
	if ev.deleted {
		return r.apply(ev)
	}
	if ev.created && r.inserted[ev.ref.segment()] {
		return nil // the document's insert Version is its create commit
	}
	state, ok := r.fileState(ev.ref)
	if !ok {
		r.unknownStart++
		return nil
	}
	isLast := r.last[ev.ref.unit] == ev.id()
	state, entityData := r.applyChange(ev, state, isLast)
	r.files[ev.ref.file] = state
	delete(r.removed, ev.ref.file)
	return r.emitChange(ev, state, entityData)
}

// fileState returns the state an event's file is replayed onto, holding the
// document (or row) the event is about: the state the replay holds, else
// the committed file, else the document's lifecycle start (start). It
// reports false when the replay knows no whole document to start from.
func (r *historyReplay) fileState(ref unitRef) (map[string]any, bool) {
	state, held := r.files[ref.file]
	if !held {
		if doc, ok := r.h.baseDoc[ref.file]; ok && !r.removed[ref.file] {
			state, held = deepCopyMap(doc), true
		}
	}
	def, _ := site.Lookup(ref.et)
	if def.RowsKey == "" {
		if held {
			return state, true
		}
		return r.start(ref)
	}
	if !held {
		target := strings.TrimPrefix(ref.file, string(ref.et)+":")
		state = map[string]any{"doctype": target, def.RowsKey: []any{}}
	}
	if findRow(state[def.RowsKey], ref.docname) != nil {
		return state, true
	}
	row, ok := r.start(ref)
	if !ok {
		return nil, false
	}
	state[def.RowsKey] = insertRow(state[def.RowsKey], row, r.h.rowOrder[ref.file])
	return state, true
}

// start is the state a document (or row) starts its lifecycle in: its end
// state with the lifecycle's replayed changes undone. It reports false
// when the end state is unknown.
func (r *historyReplay) start(ref unitRef) (map[string]any, bool) {
	end, ok := r.h.end(ref)
	if !ok {
		return nil, false
	}
	return undoChanges(end, r.undo[ref.segment()], r.decoderOf(ref)), true
}

// decoderOf is the decoder of the fields of the document ref is about.
func (r *historyReplay) decoderOf(ref unitRef) decoder {
	def, _ := site.Lookup(ref.et)
	return r.decoders(def.Doctype)
}

// applyChange applies an event to its file's state. It returns the file's
// new state and the state of the document the event is about: the file for a
// document, its row for a Custom Field / Property Setter. The document's last
// change in the replay takes the document as it is now.
func (r *historyReplay) applyChange(
	ev historyEvent, state map[string]any, isLast bool,
) (newState, entityData map[string]any) {
	if def, _ := site.Lookup(ev.ref.et); def.RowsKey != "" {
		return state, r.applyRowChange(ev, state, def.RowsKey, isLast)
	}
	if ev.creates() {
		stampCreation(state, ev.rec)
	} else {
		state = applyVersionForward(state, ev.data, r.decoderOf(ev.ref))
	}
	if cur, ok := r.h.current[ev.ref.file]; ok && isLast {
		state = deepCopyMap(cur.Data)
	}
	return state, state
}

// applyRowChange applies an event to its row in the per-DocType file state,
// adding the row in the export's order when the file does not hold it yet,
// and returns the row.
func (r *historyReplay) applyRowChange(
	ev historyEvent, state map[string]any, rowsKey string, isLast bool,
) map[string]any {
	ref := ev.ref
	row := findRow(state[rowsKey], ref.docname) // fileState put it there
	if ev.creates() {
		stampCreation(row, ev.rec)
	} else {
		applyVersionForward(row, ev.data, r.decoderOf(ref))
	}
	if cur, ok := r.h.currentRows[ref.unit]; ok && isLast {
		row = deepCopyMap(cur)
		state[rowsKey] = replaceRow(state[rowsKey], row)
	}
	return row
}

// emitChange records the file as written and emits the change's commit.
func (r *historyReplay) emitChange(ev historyEvent, state, entityData map[string]any) error {
	ref := ev.ref
	filePath := r.h.path(ref)
	r.result.SeenPaths[filePath] = true
	r.present[filePath] = true

	action := ""
	if ev.creates() {
		action = "create"
	}
	entry := HistoryEntry{
		Timestamp:   ev.rec.Creation,
		Author:      ev.rec.Owner,
		DocType:     ev.rec.RefDoctype,
		DocName:     ref.docname,
		Action:      action,
		VersionData: ev.rec.Data,
		VersionName: ev.rec.Name,
		EntityType:  ref.et,
		Module:      r.h.module(ref),
		FilePath:    filePath,
		EntityData:  entityData,
	}
	return r.emit(ReconstructedCommit{
		FilePath:    filePath,
		Content:     deepCopyMap(state),
		Author:      formatAuthor(ev.rec.Owner, r.userInfo),
		Timestamp:   ev.rec.Creation,
		When:        ev.when,
		Message:     generateCommitMessage(entry),
		VersionName: ev.rec.Name,
	})
}

// finish adds the walker's counts to the result.
func (r *historyReplay) finish(stats walkStats) *HistoryResult {
	r.result.OutsideWindow = stats.outsideWindow
	r.result.Unexported = stats.unexported + r.unknownStart
	r.result.DeletionsUnexported += stats.unexportedDeletions
	r.result.Dropped = append(r.h.dropped, stats.dropped...)
	r.result.Unplaced = r.h.unplaced
	return r.result
}

// deletionReplay replays Deleted Document rows against the replay's state.
type deletionReplay struct {
	h        *historyIndex
	files    map[string]map[string]any // file key -> replayed content
	present  map[string]bool           // export paths the replay holds
	removed  map[string]bool           // file keys removed by a deletion
	result   *HistoryResult
	userInfo map[string]site.UserInfo
	emit     func(ReconstructedCommit) error
}

// heldPaths returns the paths a file is held at now: where the replay writes
// it and where it was committed, when those differ (a module move).
func (r *deletionReplay) heldPaths(ref unitRef) []string {
	var paths []string
	for _, p := range []string{r.h.path(ref), r.h.basePath[ref.file]} {
		if p != "" && r.present[p] && (len(paths) == 0 || paths[0] != p) {
			paths = append(paths, p)
		}
	}
	return paths
}

// state returns a file's content as the replay holds it, or nil if the
// replay does not hold the file.
func (r *deletionReplay) state(ref unitRef) map[string]any {
	if state, ok := r.files[ref.file]; ok {
		return state
	}
	if doc, ok := r.h.baseDoc[ref.file]; ok && !r.removed[ref.file] {
		return deepCopyMap(doc)
	}
	return nil
}

// apply replays one deletion: the document's file is removed, or for a
// Custom Field / Property Setter its row is dropped from the DocType file
// (and the file removed once it has no rows left). A deletion of something
// the replay does not hold is only counted.
func (r *deletionReplay) apply(ev historyEvent) error {
	ref := ev.ref
	state := r.state(ref)
	paths := r.heldPaths(ref)
	if state == nil || len(paths) == 0 {
		r.result.DeletionsUnexported++
		return nil
	}
	deleted, write, ok := r.dropRow(ref, state)
	if !ok {
		r.result.DeletionsUnexported++
		return nil
	}

	c := ReconstructedCommit{
		Author:      formatAuthor(ev.rec.Owner, r.userInfo),
		Timestamp:   ev.rec.Creation,
		When:        ev.when,
		VersionName: ev.rec.Name,
	}
	filePath := write
	if write != "" {
		r.keepFile(ref, state, write, &c)
	} else {
		r.removeFile(ref, paths, &c)
		filePath = paths[0]
	}
	c.Message = generateCommitMessage(HistoryEntry{
		Timestamp:   ev.rec.Creation,
		Author:      ev.rec.Owner,
		DocType:     ev.rec.RefDoctype,
		DocName:     ref.docname,
		Action:      "delete",
		VersionName: ev.rec.Name,
		EntityType:  ref.et,
		Module:      r.h.module(ref),
		FilePath:    filePath,
		EntityData:  deleted,
	})
	r.result.Deletions++
	return r.emit(c)
}

// dropRow takes a deleted Custom Field / Property Setter row out of its
// DocType file's state. It returns what was deleted (the row, or the whole
// state for a document) and the path to write when rows remain ("" when the
// file goes). It reports false when the file does not hold the row.
func (r *deletionReplay) dropRow(
	ref unitRef, state map[string]any,
) (deleted map[string]any, write string, ok bool) {
	def, _ := site.Lookup(ref.et)
	rowsKey := def.RowsKey
	if rowsKey == "" {
		return state, "", true
	}
	row := findRow(state[rowsKey], ref.docname)
	if row == nil {
		return nil, "", false
	}
	rows := removeRowFromTable(anyRows(state[rowsKey]), row)
	if len(rows) == 0 {
		return row, "", true
	}
	state[rowsKey] = rows
	return row, r.h.path(ref), true
}

// keepFile records a DocType file that still has rows after a deletion and
// makes the commit write it.
func (r *deletionReplay) keepFile(ref unitRef, state map[string]any, write string, c *ReconstructedCommit) {
	r.files[ref.file] = state
	r.present[write] = true
	r.result.SeenPaths[write] = true
	c.FilePath, c.Content = write, deepCopyMap(state)
}

// removeFile records a file a deletion takes away and makes the commit
// remove every path it is held at.
func (r *deletionReplay) removeFile(ref unitRef, paths []string, c *ReconstructedCommit) {
	delete(r.files, ref.file)
	r.removed[ref.file] = true
	for _, p := range paths {
		r.present[p] = false
	}
	c.Removed = paths
}

// lastDeletions maps each deleted unit to its latest deletion record.
func lastDeletions(deletions []site.VersionRecord) map[string]site.VersionRecord {
	last := make(map[string]site.VersionRecord)
	for _, d := range deletions {
		def, ok := shippedDoctype(d.RefDoctype)
		if !ok {
			continue
		}
		unit := entityKey(def.Type, d.Docname)
		if prev, ok := last[unit]; !ok || lessVersion(prev, d) {
			last[unit] = d
		}
	}
	return last
}

// historyEvent is one Version (or a synthesized creation) resolved to the
// document and file it changes.
type historyEvent struct {
	rec     site.VersionRecord
	data    map[string]any
	ref     unitRef
	when    time.Time
	created bool // synthesized from the document's own creation/owner
	deleted bool // a Deleted Document row: the document was deleted
}

// isInsertVersion reports whether the event is a Version recording the
// document's insert (ADR 0012, decision 3): it has none of the four diff
// lists.
func (ev historyEvent) isInsertVersion() bool {
	return !ev.created && !ev.deleted && isInsertVersion(ev.data)
}

// creates reports whether the event commits the document's creation: a
// creation synthesized from the document, or an insert Version. Either
// stamps the state as Frappe saves a new document instead of applying a
// diff.
func (ev historyEvent) creates() bool { return ev.created || ev.isInsertVersion() }

// id identifies the event among a document's changes.
func (ev historyEvent) id() string {
	switch {
	case ev.created:
		return "+created"
	case ev.deleted:
		return "-" + ev.rec.Name
	}
	return ev.rec.Name
}

// unitRef identifies what a Version is about: the document (unit), the
// exported file holding it and the lifecycle of the document it falls in.
// Unit and file differ only for Custom Field and Property Setter rows,
// which live in their target DocType's file.
type unitRef struct {
	unit    string // "<type>:<docname>"
	file    string // "<type>:<entity name>" of the exported file
	et      site.EntityType
	docname string
	seg     int // the unit's deletions before this record in the replay's order
}

// segment is one lifecycle of a unit: the stretch of its records up to and
// including the deletion that ends it, or up to now for the last one.
type segment struct {
	unit string
	n    int
}

func (r unitRef) segment() segment { return segment{r.unit, r.seg} }

func entityKey(et site.EntityType, name string) string { return string(et) + ":" + name }

type walkStats struct {
	outsideWindow       int
	unexported          int
	unexportedDeletions int
	dropped             []string
}

// outside counts a record outside the window. A deletion there is not
// counted.
func (s *walkStats) outside(v site.VersionRecord) {
	if !v.Deleted {
		s.outsideWindow++
	}
}

// notExported counts a record of a document outside the export.
func (s *walkStats) notExported(v site.VersionRecord) {
	if v.Deleted {
		s.unexportedDeletions++
	} else {
		s.unexported++
	}
}

// historyWalker merges the staged Version streams (plus any synthesized
// creations) and resolves each record to a historyEvent.
type historyWalker struct {
	f              *Fetcher
	tmpDir         string
	customDoctypes map[string]bool
	index          *historyIndex
	window         HistoryWindow
	synthetic      []site.VersionRecord
	deletions      []site.VersionRecord // Deleted Document rows, oldest first

	// skipUntil maps a document the pull cannot start from (neither
	// committed nor held before its deletion) to its last deletion: its
	// changes up to and including that deletion are skipped.
	skipUntil map[string]string
}

// walk calls fn for every record the replay takes, in global chronological
// order, and counts the records it skips.
func (w *historyWalker) walk(fn func(historyEvent) error) (walkStats, error) {
	var stats walkStats
	readers, closers, err := w.openStreams()
	defer func() {
		for _, c := range closers {
			_ = c.Close() // read only: a close error loses nothing
		}
	}()
	if err != nil {
		return stats, err
	}
	skipUntil := make(map[string]string, len(w.skipUntil))
	for k, v := range w.skipUntil {
		skipUntil[k] = v
	}
	segs := make(map[string]int) // unit -> deletions met so far

	err = mergeVersions(readers, func(v site.VersionRecord) error {
		ev, ok := w.event(v, skipUntil, segs, &stats)
		if !ok {
			return nil
		}
		return fn(ev)
	})
	return stats, err
}

// openStreams opens the staged stream of each enabled doctype that has one,
// then the synthesized creations and the deletions as streams of their own.
// The closers hold the files opened so far, also on error.
func (w *historyWalker) openStreams() ([]io.Reader, []io.Closer, error) {
	var readers []io.Reader
	var closers []io.Closer
	for _, dt := range w.f.enabledVersionedDoctypes() {
		file, err := os.Open(versionJSONLPath(w.tmpDir, dt))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return readers, closers, fmt.Errorf("open %s versions: %w", dt, err)
		}
		readers = append(readers, file)
		closers = append(closers, file)
	}
	for _, recs := range [][]site.VersionRecord{w.synthetic, w.deletions} {
		if len(recs) == 0 {
			continue
		}
		stream, err := recordStream(recs)
		if err != nil {
			return readers, closers, err
		}
		readers = append(readers, stream)
	}
	return readers, closers, nil
}

// recordStream encodes records as a JSONL stream.
func recordStream(recs []site.VersionRecord) (io.Reader, error) {
	var buf bytes.Buffer
	for _, rec := range recs {
		line, err := json.Marshal(rec)
		if err != nil {
			return nil, fmt.Errorf("encode version %s: %w", rec.Name, err)
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	return &buf, nil
}

// event resolves one merged record to a historyEvent. It reports false for a
// record the replay does not take, counting it in stats. segs counts each
// unit's deletions met so far, every one of them, so a record's lifecycle
// is the same in both passes and matches the index's deletions.
func (w *historyWalker) event(
	v site.VersionRecord, skipUntil map[string]string, segs map[string]int, stats *walkStats,
) (historyEvent, bool) {
	def, ok := shippedDoctype(v.RefDoctype)
	if !ok {
		return historyEvent{}, false
	}
	et := def.Type
	seg := segs[entityKey(et, v.Docname)]
	if v.Deleted {
		segs[entityKey(et, v.Docname)]++
	}
	if !w.inScope(et, v) {
		return historyEvent{}, false
	}
	when, hasWhen := w.window.ParseSiteTime(v.Creation)
	if !v.Synthetic && hasWhen && !w.window.Contains(when) {
		stats.outside(v)
		return historyEvent{}, false
	}
	ref, ok := w.index.resolve(et, v.Docname)
	ref.seg = seg
	if !ok || skipped(skipUntil, ref.unit, v) {
		stats.notExported(v)
		return historyEvent{}, false
	}
	if v.Deleted {
		return historyEvent{rec: v, ref: ref, when: when, deleted: true}, true
	}
	data, ok := versionDiff(v, stats)
	if !ok {
		return historyEvent{}, false
	}
	return historyEvent{rec: v, data: data, ref: ref, when: when, created: v.Synthetic}, true
}

// inScope reports whether a record's doctype history is replayed. DocType
// history is dominated by framework churn; keep only the docnames confirmed
// custom (current custom set + confirmed-deleted). A deletion needs no such
// vouching: it only removes what the replay holds. Nor does a creation weg
// synthesizes: it comes from an exported document, or from the data of a
// deleted one that matched the export's filter.
func (w *historyWalker) inScope(et site.EntityType, v site.VersionRecord) bool {
	return et != site.EntityDocType || v.Deleted || v.Synthetic || w.customDoctypes[v.Docname]
}

// skipped reports whether a unit's record falls before the end of its
// skipped stretch, ending the stretch at its last deletion.
func skipped(skipUntil map[string]string, unit string, v site.VersionRecord) bool {
	until, skip := skipUntil[unit]
	if !skip {
		return false
	}
	if v.Deleted && v.Name == until {
		delete(skipUntil, unit)
	}
	return true
}

// versionDiff decodes a record's diff. A record whose data is not JSON is
// dropped and named in stats.
func versionDiff(v site.VersionRecord, stats *walkStats) (map[string]any, bool) {
	var data map[string]any
	if v.Data == "" {
		return data, true
	}
	if err := json.Unmarshal([]byte(v.Data), &data); err != nil {
		stats.dropped = append(stats.dropped,
			fmt.Sprintf("version %s (%s/%s): bad data JSON: %v", v.Name, v.RefDoctype, v.Docname, err))
		return nil, false
	}
	return data, true
}

// historyIndex knows which documents exist now (entities), in the
// committed export (baseline) and, for those deleted in the window, at each
// deletion (deletions), and where each one's file lives.
type historyIndex struct {
	current     map[string]site.Entity    // file key -> current entity
	currentRows map[string]map[string]any // row unit -> current row
	rowFile     map[string]string         // row unit -> file key (current, else committed)
	rowOrder    map[string]map[string]int // file key -> row name -> position now
	basePath    map[string]string         // file key -> committed path
	baseDoc     map[string]map[string]any // file key -> committed content
	baseRows    map[string]bool           // row units present in committed files

	// deletions holds each unit's deletions in the window, in the
	// replay's order; deletion n ends the unit's lifecycle n.
	deletions map[string][]deletedDoc
	// placed is where a file no current or committed document places
	// lives: one only deleted documents (or rows) held.
	placed map[string]placement
	// dropped and unplaced name the deletions whose data could not be
	// read and the deleted documents filed under the catch-all module.
	dropped, unplaced []string
	// scope is [scope] modules: a deleted document filed outside it is
	// left unknown, as one the export never held.
	scope moduleScope
}

func newHistoryIndex(entities []site.Entity, baseline map[string][]byte) *historyIndex {
	h := &historyIndex{
		deletions:   make(map[string][]deletedDoc),
		placed:      make(map[string]placement),
		current:     make(map[string]site.Entity),
		currentRows: make(map[string]map[string]any),
		rowFile:     make(map[string]string),
		rowOrder:    make(map[string]map[string]int),
		basePath:    make(map[string]string),
		baseDoc:     make(map[string]map[string]any),
		baseRows:    make(map[string]bool),
	}
	for _, e := range entities {
		h.addCurrent(e)
	}
	paths := make([]string, 0, len(baseline))
	for p := range baseline {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		h.addCommitted(p, baseline)
	}
	return h
}

// addCurrent indexes an entity exported now and, for a per-DocType file, its
// rows and their order.
func (h *historyIndex) addCurrent(e site.Entity) {
	key := entityKey(e.Type, e.Name)
	h.current[key] = e
	def, _ := site.Lookup(e.Type)
	rowsKey := def.RowsKey
	if rowsKey == "" {
		return
	}
	order := make(map[string]int)
	for i, row := range rowList(e.Data[rowsKey]) {
		name := getString(row, "name")
		if name == "" {
			continue
		}
		unit := entityKey(e.Type, name)
		h.currentRows[unit] = row
		h.rowFile[unit] = key
		order[name] = i
	}
	h.rowOrder[key] = order
}

// addCommitted indexes a committed file of the export layout, as the whole
// document its JSON and sibling files in baseline make, and, for a
// per-DocType file, its rows. Sibling files are read with their JSON, not
// on their own. A document committed at two paths (moved module) is
// indexed at the path it is exported at now.
func (h *historyIndex) addCommitted(p string, baseline map[string][]byte) {
	et, ok := entityTypeOfPath(p)
	if !ok {
		return
	}
	doc, err := export.Assemble(et, p, export.FilesReader(baseline))
	if err != nil {
		return
	}
	def, _ := site.Lookup(et)
	rowsKey := def.RowsKey
	nameField := "name"
	if rowsKey != "" {
		nameField = "doctype"
	}
	key := entityKey(et, getString(doc, nameField))
	if strings.HasSuffix(key, ":") {
		return
	}
	if prev, dup := h.basePath[key]; dup && (prev == h.currentPath(key) || p != h.currentPath(key)) {
		return
	}
	h.basePath[key] = p
	h.baseDoc[key] = doc
	if rowsKey != "" {
		h.addCommittedRows(et, key, doc[rowsKey])
	}
}

// addCommittedRows indexes the rows of a committed per-DocType file. A row
// exported now stays with the file it is exported in.
func (h *historyIndex) addCommittedRows(et site.EntityType, key string, rows any) {
	for _, row := range rowList(rows) {
		name := getString(row, "name")
		if name == "" {
			continue
		}
		unit := entityKey(et, name)
		h.baseRows[unit] = true
		if _, ok := h.rowFile[unit]; !ok {
			h.rowFile[unit] = key
		}
	}
}

func (h *historyIndex) currentPath(key string) string {
	if e, ok := h.current[key]; ok {
		return e.FilePath
	}
	return ""
}

// resolve maps a Version's document to its unit and file. It fails for a
// document (or Custom Field / Property Setter row) that is neither
// committed, nor exported now, nor deleted in the window with its data
// known: system generated, or created and deleted unseen.
func (h *historyIndex) resolve(et site.EntityType, docname string) (unitRef, bool) {
	unit := entityKey(et, docname)
	if def, _ := site.Lookup(et); def.RowsKey != "" {
		file, ok := h.rowFile[unit]
		if !ok {
			return unitRef{}, false
		}
		return unitRef{unit: unit, file: file, et: et, docname: docname}, true
	}
	_, cur := h.current[unit]
	_, base := h.basePath[unit]
	if !cur && !base && !h.deletedWithData(unit) {
		return unitRef{}, false
	}
	return unitRef{unit: unit, file: unit, et: et, docname: docname}, true
}

// path is the file a unit's changes are written to: where the document was
// when the deletion that ends its lifecycle took it, else where it is
// exported now, else where it was committed, else where the deleted
// documents or rows of its file place it.
func (h *historyIndex) path(ref unitRef) string {
	if d, ok := h.deletion(ref); ok && d.data != nil && d.path != "" {
		return d.path
	}
	if e, ok := h.current[ref.file]; ok {
		return e.FilePath
	}
	if p, ok := h.basePath[ref.file]; ok {
		return p
	}
	if p, ok := h.placed[ref.file]; ok {
		return p.path
	}
	return export.FilePath(ref.et, ref.docname, "_")
}

func (h *historyIndex) module(ref unitRef) string {
	if d, ok := h.deletion(ref); ok && d.data != nil && d.module != "" {
		return d.module
	}
	if e, ok := h.current[ref.file]; ok {
		return e.Module
	}
	if p, ok := h.placed[ref.file]; ok {
		return p.module
	}
	return "_"
}

// unknownBeforeDeletion returns the documents deleted in the window that
// the committed export does not hold and no deletion's data describes,
// mapped to their last deletion: the replay has no state to replay their
// earlier changes or that deletion against. Whatever they are now starts
// after it.
func (h *historyIndex) unknownBeforeDeletion(lastDeletion map[string]site.VersionRecord) map[string]string {
	skip := make(map[string]string)
	for unit, d := range lastDeletion {
		et := site.EntityType(strings.SplitN(unit, ":", 2)[0])
		held := h.baseRows[unit]
		if def, _ := site.Lookup(et); def.RowsKey == "" {
			_, held = h.basePath[unit]
		}
		if !held && !h.deletedWithData(unit) {
			skip[unit] = d.Name
		}
	}
	return skip
}

// creations synthesizes a creation record for every document (or row)
// exported now, created inside the window, and either missing from the
// baseline or created again after a deletion in the window (lastDeletion),
// and for every lifecycle a deletion's data describes (deletedCreations).
// v15 and v16 write no Version on insert, so without these a new document
// would first appear in whichever later change touched it, credited to that
// editor. Where the window holds an insert Version for the document, the
// replay drops this record and commits the Version instead.
func (h *historyIndex) creations(
	window HistoryWindow, lastDeletion map[string]site.VersionRecord,
) []site.VersionRecord {
	var recs []site.VersionRecord
	for key, e := range h.current {
		if def, ok := shippedType(e.Type); !ok || def.RowsKey != "" {
			continue
		}
		if _, base := h.basePath[key]; base && !hasDeletion(lastDeletion, key) {
			continue
		}
		recs = appendCreation(recs, window, lastDeletion, e.Type, e.Name, e.Data)
	}
	for unit, row := range h.currentRows {
		if h.baseRows[unit] && !hasDeletion(lastDeletion, unit) {
			continue
		}
		recs = appendCreation(recs, window, lastDeletion, h.current[h.rowFile[unit]].Type, getString(row, "name"), row)
	}
	recs = append(recs, h.deletedCreations(window)...)
	sort.Slice(recs, func(i, j int) bool {
		if recs[i].Creation != recs[j].Creation {
			return recs[i].Creation < recs[j].Creation
		}
		return recs[i].RefDoctype+recs[i].Docname < recs[j].RefDoctype+recs[j].Docname
	})
	return recs
}

// appendCreation appends the creation record of a document created inside
// the window and after its last deletion, by its owner at its creation time.
func appendCreation(
	recs []site.VersionRecord, window HistoryWindow, lastDeletion map[string]site.VersionRecord,
	et site.EntityType, docname string, doc map[string]any,
) []site.VersionRecord {
	creation := getString(doc, "creation")
	t, ok := window.ParseSiteTime(creation)
	if !ok || (!window.Since.IsZero() && !t.After(window.Since)) {
		return recs
	}
	if d, ok := lastDeletion[entityKey(et, docname)]; ok {
		if dt, ok := window.ParseSiteTime(d.Creation); ok && !t.After(dt) {
			return recs // this document predates its deletion: it is not a new one
		}
	}
	def, _ := shippedType(et)
	return append(recs, site.VersionRecord{
		RefDoctype: def.Doctype,
		Docname:    docname,
		Owner:      getString(doc, "owner"),
		Creation:   creation,
		Synthetic:  true,
	})
}

func hasDeletion(lastDeletion map[string]site.VersionRecord, unit string) bool {
	_, ok := lastDeletion[unit]
	return ok
}

// stampCreation sets a document rebuilt for its creation commit to how it
// was saved on insert: Frappe sets modified to the creation time and
// modified_by to the owner. Fields the export does not carry stay absent.
func stampCreation(doc map[string]any, rec site.VersionRecord) {
	if _, ok := doc["modified"]; ok {
		doc["modified"] = rec.Creation
	}
	if _, ok := doc["modified_by"]; ok && rec.Owner != "" {
		doc["modified_by"] = rec.Owner
	}
}

// undoChanges returns a copy of doc with the given Version diffs (oldest
// first) undone, newest first, their values read by dec.
func undoChanges(doc map[string]any, diffs []map[string]any, dec decoder) map[string]any {
	state := deepCopyMap(doc)
	for i := len(diffs) - 1; i >= 0; i-- {
		state = revertVersion(state, diffs[i], dec)
	}
	return state
}

// EntityTypeOfPath returns the entity type of an exported entity file, by
// its layout (see entityTypeOfPath).
func EntityTypeOfPath(p string) (site.EntityType, bool) { return entityTypeOfPath(p) }

// entityTypeOfPath recognises an exported entity file by its layout:
// <module>/<type>/<name>.json, or <module>/<type>/<name>/<name>.json for a
// type the registry files in a folder per document.
func entityTypeOfPath(p string) (site.EntityType, bool) {
	parts := strings.Split(p, "/")
	if len(parts) < 3 || !strings.HasSuffix(p, ".json") || strings.HasPrefix(parts[0], ".") {
		return "", false
	}
	et := site.EntityType(parts[1])
	def, ok := shippedType(et)
	inLayout := len(parts) == 3
	if def.FolderPerDoc {
		inLayout = len(parts) == 4 && parts[2]+".json" == parts[3]
	}
	if !ok || !inLayout {
		return "", false
	}
	return et, true
}

// rowList returns the map rows of a child-table-like list value: []any as
// decoded from JSON, or []map[string]any as the fetcher builds the
// per-DocType Custom Field / Property Setter lists.
func rowList(v any) []map[string]any {
	if rows, ok := v.([]map[string]any); ok {
		return rows
	}
	list, _ := v.([]any)
	rows := make([]map[string]any, 0, len(list))
	for _, item := range list {
		if row, ok := item.(map[string]any); ok {
			rows = append(rows, row)
		}
	}
	return rows
}

func findRow(list any, name string) map[string]any {
	for _, row := range rowList(list) {
		if getString(row, "name") == name {
			return row
		}
	}
	return nil
}

// anyRows returns a row list as []any, converting the fetcher's
// []map[string]any shape.
func anyRows(list any) []any {
	if typed, ok := list.([]map[string]any); ok {
		rows := make([]any, len(typed))
		for i, r := range typed {
			rows[i] = r
		}
		return rows
	}
	rows, _ := list.([]any)
	return rows
}

func replaceRow(list any, row map[string]any) []any {
	rows := anyRows(list)
	name := getString(row, "name")
	for i, item := range rows {
		if r, ok := item.(map[string]any); ok && getString(r, "name") == name {
			rows[i] = row
		}
	}
	return rows
}

// insertRow adds row to list and orders the rows as the current export
// does (order: row name -> position); rows it does not know keep their
// relative order at the end.
func insertRow(list any, row map[string]any, order map[string]int) []any {
	rows := append(anyRows(list), row)
	pos := func(item any) int {
		if r, ok := item.(map[string]any); ok {
			if i, ok := order[getString(r, "name")]; ok {
				return i
			}
		}
		return len(order)
	}
	sort.SliceStable(rows, func(i, j int) bool { return pos(rows[i]) < pos(rows[j]) })
	return rows
}

// ResolveCustomDoctypes returns the set of DocType docnames whose history is in
// scope: every currently-custom DocType, plus any deleted DocType confirmed to
// have been custom via Frappe's Deleted Document trash. currentCustom is the set
// of DocType names fetched with custom=1.
func (f *Fetcher) ResolveCustomDoctypes(
	ctx context.Context, tmpDir string, currentCustom map[string]bool,
) (map[string]bool, error) {
	result := make(map[string]bool, len(currentCustom))
	for k := range currentCustom {
		result[k] = true
	}
	unknown, err := unvouchedDoctypes(tmpDir, result)
	if err != nil {
		return nil, err
	}
	if len(unknown) == 0 {
		return result, nil
	}
	// ponytail: if trash is disabled/pruned, unprovable names are skipped.
	confirmed, ok := f.customInTrash(ctx, unknown)
	if !ok {
		return result, nil
	}
	for _, name := range confirmed {
		result[name] = true
	}
	return result, nil
}

// unvouchedDoctypes gathers the DocType docnames seen in the staged history
// that known does not already vouch for.
func unvouchedDoctypes(tmpDir string, known map[string]bool) (map[string]bool, error) {
	unknown := make(map[string]bool)
	file, err := os.Open(versionJSONLPath(tmpDir, "DocType"))
	if err != nil {
		if os.IsNotExist(err) {
			return unknown, nil
		}
		return nil, fmt.Errorf("open DocType versions: %w", err)
	}
	defer func() { _ = file.Close() }() // read only: a close error loses nothing
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 1024*1024), 16*1024*1024)
	for scanner.Scan() {
		var v site.VersionRecord
		if json.Unmarshal(scanner.Bytes(), &v) == nil && v.Docname != "" && !known[v.Docname] {
			unknown[v.Docname] = true
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read DocType versions: %w", err)
	}
	return unknown, nil
}

// customInTrash returns the names in unknown that Frappe's Deleted Document
// trash shows were custom DocTypes. Deleted doctypes are few, so it fetches
// them all and intersects rather than sending a huge `in` filter. It reports
// false when the trash cannot be read, so the caller falls back to the
// names it can vouch for.
func (f *Fetcher) customInTrash(ctx context.Context, unknown map[string]bool) ([]string, bool) {
	deleted, err := f.Client.GetAll(ctx, "Deleted Document",
		map[string]any{"deleted_doctype": "DocType"},
		[]string{"deleted_name", "data"})
	if err != nil {
		return nil, false
	}
	var confirmed []string
	for _, d := range deleted {
		name := getString(d, "deleted_name")
		if !unknown[name] {
			continue
		}
		var doc map[string]any
		if json.Unmarshal([]byte(getString(d, "data")), &doc) == nil && isTruthy(doc["custom"]) {
			confirmed = append(confirmed, name)
		}
	}
	return confirmed, true
}
