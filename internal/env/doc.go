// Package env reconciles a bench's configuration with what is on disk.
//
// Compute probes the bench and returns a plan: the ordered steps that would
// bring it to what weg.toml describes, each with the reason it is needed.
// A step whose probe shows it satisfied is left out, so a second sync right
// after a successful one plans nothing.
//
// Sync never drops a site or an app. One that is gone from weg.toml but
// that weg created is listed as kept, with the explicit command that
// removes it. .weg/state.json records only what weg owns: the sites and
// apps it created and the fingerprints that make a sync a no-op.
package env
