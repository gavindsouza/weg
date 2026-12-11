package creds

import (
	"fmt"
	"io"
)

// redacted is what a Secret shows in place of its value.
const redacted = "[redacted]"

// Secret is a credential's secret part. Printing, formatting or marshalling
// it gives "[redacted]"; Reveal is the only way to read the value.
type Secret string

// Reveal returns the secret value.
func (s Secret) Reveal() string { return string(s) }

// String returns "[redacted]".
func (Secret) String() string { return redacted }

// GoString returns "[redacted]", for %#v.
func (Secret) GoString() string { return redacted }

// Format writes "[redacted]" for every verb and flag.
func (Secret) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, redacted)
}

// MarshalJSON returns the JSON string "[redacted]".
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

// MarshalText returns "[redacted]".
func (Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// Source says where a credential came from.
type Source string

// Credential sources, highest precedence first.
const (
	SourceFlags   Source = "flags"
	SourceEnv     Source = "env"
	SourceExport  Source = "export"
	SourceFile    Source = "file"
	SourceKeyring Source = "keyring"
)

// Credential is one site's API key and secret, and where they came from.
type Credential struct {
	Key    string
	Secret Secret
	Source Source
}
