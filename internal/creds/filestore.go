package creds

import (
	"context"

	"github.com/gavindsouza/weg/internal/files/credtoml"
)

// FileStore keeps credentials in the 0600 credentials file, one [site]
// table per host. Each write locks the file and replaces it atomically, so
// saving one host never loses another.
type FileStore struct {
	path string
}

// NewFileStore returns the store over the credentials file at path.
func NewFileStore(path string) *FileStore { return &FileStore{path: path} }

// Kind returns KindFile.
func (*FileStore) Kind() Kind { return KindFile }

// Get returns host's key and secret. A host that is missing, holds no key
// and secret, or is recorded in the keyring is not found here.
func (s *FileStore) Get(_ context.Context, host string) (Credential, error) {
	f, err := credtoml.Read(s.path)
	if err != nil {
		return Credential{}, err
	}
	e, ok := f.Sites[host]
	if !ok || e.Store == credtoml.StoreKeyring || (e.APIKey == "" && e.APISecret == "") {
		return Credential{}, notFound(KindFile, host)
	}
	return Credential{Key: e.APIKey, Secret: Secret(e.APISecret), Source: SourceFile}, nil
}

// Set records host as held in the file, with c's key and secret. Other
// fields of host's entry are kept.
func (s *FileStore) Set(_ context.Context, host string, c Credential) error {
	return credtoml.UpdateSite(s.path, host, func(old credtoml.Entry, _ bool) (credtoml.Entry, bool, error) {
		old.APIKey, old.APISecret, old.Store = c.Key, c.Secret.Reveal(), credtoml.StoreFile
		return old, true, nil
	})
}

// Delete removes host's entry.
func (s *FileStore) Delete(_ context.Context, host string) error {
	var missing bool
	err := credtoml.UpdateSite(s.path, host, func(_ credtoml.Entry, found bool) (credtoml.Entry, bool, error) {
		missing = !found
		return credtoml.Entry{}, false, nil
	})
	if err == nil && missing {
		return notFound(KindFile, host)
	}
	return err
}
