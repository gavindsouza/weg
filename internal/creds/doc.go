// Package creds holds site API credentials in one of two stores: the
// system keyring, or the 0600 credentials file.
//
// Detect picks the store from the environment and the configured store
// without touching either one, so a headless run never reaches the keyring.
// The keyring store probes the keyring once per process, lazily, within
// DefaultProbeTimeout, and bounds every later call by DefaultCallTimeout.
// A Secret never prints, marshals or formats as its value; Reveal is the
// only way to read it.
package creds
