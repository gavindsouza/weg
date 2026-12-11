package creds

import "sync"

var (
	hookMu      sync.Mutex
	hookKeyring = SystemKeyring()
)

// UseKeyring makes k the keyring that Default and a New without a Keyring
// use, until restore is called. It is the seam for the acceptance harness
// and tests: the harness puts a fake in place before it runs weg in
// process, so no test reaches the system keyring.
func UseKeyring(k Keyring) (restore func()) {
	hookMu.Lock()
	defer hookMu.Unlock()
	prev := hookKeyring
	hookKeyring = k
	return func() {
		hookMu.Lock()
		defer hookMu.Unlock()
		hookKeyring = prev
	}
}

func currentKeyring() Keyring {
	hookMu.Lock()
	defer hookMu.Unlock()
	return hookKeyring
}
