package creds

// Kind names a credentials store.
type Kind string

// The two stores. The names carry a Kind prefix because Keyring is the
// keyring interface.
const (
	KindFile    Kind = "file"
	KindKeyring Kind = "keyring"
)
