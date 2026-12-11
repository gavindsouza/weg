package creds

// These strings name where a secret is kept and never the secret: none of
// the structs they format holds one.

const (
	inKeyring = "the system keyring"
	onlyYou   = " (readable only by you)"
)

// String says where the credential was saved, and why the keyring was not
// used when its probe failed.
func (s Saved) String() string {
	var msg string
	switch s.Store {
	case KindKeyring:
		msg = "Credentials for " + s.Host + " saved in " + inKeyring
	case KindFile:
		msg = "Credentials for " + s.Host + " saved in " + s.Path + onlyYou
	}
	if s.Fallback != "" {
		msg += "; no usable keyring: " + s.Fallback
	}
	if s.LeftInKeyring {
		msg += ". The earlier copy is still in " + inKeyring + ", which weg does not use in this session"
	}
	return msg
}

// String says what was removed.
func (r Removed) String() string {
	switch {
	case r.Keyring && r.File:
		return "Credentials for " + r.Host + " removed from " + inKeyring + " and " + r.Path
	case r.Keyring:
		return "Credentials for " + r.Host + " removed from " + inKeyring
	case r.File:
		return "Credentials for " + r.Host + " removed from " + r.Path
	}
	return "No credentials for " + r.Host + " were stored"
}

// String says where the credential comes from.
func (l Location) String() string {
	switch l.Source {
	case SourceFlags:
		return "Credentials come from --api-key and --api-secret"
	case SourceEnv:
		return "Credentials come from " + EnvKeyVar + " and " + EnvSecretVar
	case SourceExport:
		return "Credentials for " + l.Host + " are in " + l.Path + onlyYou
	case SourceFile:
		return "Credentials for " + l.Host + " are stored in " + l.Path + onlyYou
	case SourceKeyring:
		return "Credentials for " + l.Host + " are stored in " + inKeyring + ", as recorded in " + l.Path
	case SourceNone:
	}
	if l.Problem != "" {
		return "Credentials for " + l.Host + " could not be read: " + l.Problem
	}
	return "No credentials stored for " + l.Host
}
