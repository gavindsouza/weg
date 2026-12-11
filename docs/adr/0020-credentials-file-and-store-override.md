---
status: accepted
date: 2026-12-04
decision-makers: repository owner
---

# Credentials file keyed by host, a store override, and the keyring error codes

This record amends [0017](0017-detect-a-usable-keyring.md) and keeps [0011](0011-credentials-in-keyring-with-file-fallback.md). Everything in 0017 that is not named here still holds.

## Context and Problem Statement

0017 fixed how weg detects a usable keyring but left five things open for the build: what the recorded store is keyed by, how the file can override detection, what happens to the credentials file an export carries, which error codes a refused or failed keyring call gets, and what logout does when it cannot reach the keyring. Building it also showed that the credentials codec and the old save path lost another host's entry when two logins ran at once.

## Decision Outcome

- **Keyed by host, not URL.** The `[site."<host>"]` tables in `~/.config/weg/credentials.toml` and the keyring account are both the site host. Files written before the keyring existed already use the host, so they stay readable as they are. 0017's "URL" means this host.
- **A `store` key sets the default.** A top-level `store = "file"` or `"keyring"` in the credentials file forces the store like `WEG_CREDENTIALS_STORE` does. The environment variable wins over the file. Both are checked before the `CI`, SSH, D-Bus and display rules; a forced keyring that fails is an error. A value other than the two is a usage error.
- **The export's own file stays.** A clone that was not saved to a store keeps `.weg/credentials.toml` in the export, which `.weg/.gitignore` lists. It sits between the environment and the global file in the lookup order. When the store holds the secret, clone writes no such file.
- **Error codes.**
  - `keyring_unavailable`, exit 3: a headless or non-interactive session reads or removes a host recorded as keyring. The keyring is not called. The message names `WEG_API_KEY` and `WEG_API_SECRET` and `WEG_CREDENTIALS_STORE=keyring`.
  - `keyring_failed`: the keyring was chosen, by force or because the probe passed, and a call failed. Never retried against the file.
  - `keyring_timeout`: a call did not answer in time. The 3 second probe limit is the unforced case; later calls have 15 seconds.
- **Logout refuses rather than half-removes.** Under a file decision, `logout` for a host recorded as keyring fails with `keyring_unavailable` and leaves the file record, so the secret is not orphaned in a keyring weg can no longer reach.
- **Saving keeps other hosts.** Every write to the credentials file holds a file lock for the whole read, change and atomic replace, and keeps keys and tables it does not own.
- **The codec is `internal/files/credtoml`.** It was `credfile` in phase 4 and is renamed after the file it reads, because the gate treats a new component name as a new rule that must be allowed.
- **Wording.** `login`, `logout` and `status` say where the secret is, never the secret. They are documented in [credentials](../credentials.md).

### Consequences

- 0017's CI recipe is out of date: the working script runs `gnome-keyring-daemon --foreground --login`, then `--start`, and checks the bus owner before the test (`scripts/secret-service-test.sh`).
- A user with old files sees no change until they log in again; then the entry moves only if the keyring is chosen.
- Not covered by any test: macOS Keychain, KDE ksecretd while locked, a real unlock dialog, and Secret Service providers other than gnome-keyring.

## More Information

### Evidence

Concurrent writers (the file codec and the manager each have one; both keep every host):

```
--- PASS: TestUpdateSiteConcurrentWriters (0.53s)
--- PASS: TestFileStoreConcurrentHosts
--- PASS: TestConcurrentSavesKeepBothHosts
```

Before the lock, the same test lost entries (recorded in the phase notes as `credtoml-nolock`).

`scripts/secret-service-test.sh`, a private session bus with a throwaway gnome-keyring in a temp dir, stopped by recorded pid:

```
== gnome-keyring owns org.freedesktop.secrets (pid 4048033, confirmed by the bus)
--- PASS: TestRealSecretService (0.02s)
== stopped gnome-keyring (pid 4048033)
== stall stub owns org.freedesktop.secrets (pid 4048542, confirmed by the bus)
    secretservice_test.go:121: probe returned after 3.002s: keyring is locked or did not answer in 3s
--- PASS: TestStalledSecretServiceProbeLimit (3.00s)
== no recorded pid is running
secret-service-test: real Secret Service exit 0, stalled probe exit 0, recorded pids left running: 0
```

The test skips with its reason when no Secret Service tools are available; the owner's keyring and `~/.config/weg` are not used, because the script sets `HOME` and the XDG directories to temp dirs.
