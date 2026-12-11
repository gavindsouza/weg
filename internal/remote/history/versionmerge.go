/*
Copyright © 2025 Gavin <me@gavv.in>

k-way merge of per-doctype Version JSONL streams into global chronological order.
*/

package history

import (
	"encoding/json"
	"io"

	"github.com/gavindsouza/weg/internal/remote/site"
)

// mergeVersions reads VersionRecords from each reader (one JSON value per line,
// each stream already sorted by creation asc) and calls emit for every record in
// global order by (Creation, Name). Memory is bounded to one buffered record per
// stream regardless of total version count.
//
// ponytail: linear min-scan over streams — with ~10 doctypes a heap buys nothing.
// A stream that fails to decode (e.g. a truncated trailing line) is treated as
// exhausted; its error is returned after all other streams drain.
func mergeVersions(readers []io.Reader, emit func(site.VersionRecord) error) error {
	m := newVersionMerge(readers)
	for best := m.next(); best != nil; best = m.next() {
		if err := emit(*best.head); err != nil {
			return err
		}
		m.advance(best)
	}
	return m.firstErr // all streams drained
}

// versionStream is one stream of the merge with its next record buffered.
type versionStream struct {
	dec  *json.Decoder
	head *site.VersionRecord
	done bool
}

// versionMerge holds the streams of a merge and the first decode error.
type versionMerge struct {
	streams  []*versionStream
	firstErr error
}

// newVersionMerge opens a stream per reader and buffers each one's first
// record, in reader order.
func newVersionMerge(readers []io.Reader) *versionMerge {
	m := &versionMerge{streams: make([]*versionStream, len(readers))}
	for i, r := range readers {
		m.streams[i] = &versionStream{dec: json.NewDecoder(r)}
	}
	for _, s := range m.streams {
		m.advance(s)
	}
	return m
}

// advance loads the next record into s.head, or marks the stream done. A
// record with the name of the one before it in the stream is the same
// Version staged twice, so it is dropped. Records weg derives carry no
// name and are never dropped.
func (m *versionMerge) advance(s *versionStream) {
	for {
		var v site.VersionRecord
		if err := s.dec.Decode(&v); err != nil {
			if err != io.EOF && m.firstErr == nil {
				m.firstErr = err
			}
			s.head, s.done = nil, true
			return
		}
		if s.head == nil || v.Name == "" || v.Name != s.head.Name {
			s.head = &v
			return
		}
	}
}

// next returns the stream with the smallest live head, or nil once every
// stream is done.
func (m *versionMerge) next() *versionStream {
	var best *versionStream
	for _, s := range m.streams {
		if s.done {
			continue
		}
		if best == nil || lessVersion(*s.head, *best.head) {
			best = s
		}
	}
	return best
}

// lessVersion orders by creation timestamp, then name for stability. Creation is
// a Frappe datetime string ("2024-01-02 03:04:05.123456") which sorts lexically.
func lessVersion(a, b site.VersionRecord) bool {
	if a.Creation != b.Creation {
		return a.Creation < b.Creation
	}
	return a.Name < b.Name
}
