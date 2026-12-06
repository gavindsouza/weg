/*
Copyright © 2025 Gavin <me@gavv.in>

The commits a history replay records, as a writer takes them.
*/

package gitx

// ModeFile is the git mode of every file a replay writes.
const ModeFile = 0o100644

// FileWrite is one file a replayed commit writes, relative to the export
// dir.
type FileWrite struct {
	Path string
	Mode uint32
	Data []byte
}

// StateDir is the export's directory for weg's own files. Only a
// commit's State writes may name a path in it.
const StateDir = ".weg"

// ReplayCommit is one replayed commit: Removed is applied first, then
// Writes, then State.
type ReplayCommit struct {
	Author  string // "Name <email>" as git commit --author takes it; "" means the configured author
	Date    string // RFC 3339 with the site's offset (author and committer date); "" means now
	Message string // before git's message cleanup
	Removed []string
	Writes  []FileWrite
	// State writes weg's own files under StateDir, such as site.toml. Site
	// content never goes there, so Removed and Writes refuse such paths.
	State []FileWrite
	Label string // the Version it came from, for errors
}
