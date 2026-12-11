---
status: accepted
date: 2026-12-03
decision-makers: repository owner
---

# Detecting a usable keyring, and falling back to the 0600 file

Amended by [0020](0020-credentials-file-and-store-override.md).

Source: rebuild proposal, phase 0, where it was record 0007.

## Context and Problem Statement

Design decision 10 stores site API keys in the OS keyring when one is usable and in a 0600 file otherwise, and weg must never block or prompt on a headless machine. That needs a rule for "usable" and time limits. The design said the GitHub CLI pins go-keyring v0.2.8 and "wraps it with a time limit", and gave the Linux rule as `DBUS_SESSION_BUS_ADDRESS` plus a display, then one 3-second probe read.

Tested on 2026-12-03 on a Linux KDE Wayland desktop (Secret Service from ksecretd), in containers with no D-Bus, and on private session buses with gnome-keyring 50 and with a stub Secret Service that never answers. All runs used `github.com/zalando/go-keyring v0.2.8` built with `CGO_ENABLED=0` against a throwaway service name; no other keyring item was read or listed.

### What was established

- **The GitHub CLI** pins go-keyring v0.2.8 and wraps each call with a 60-second limit, not 3 seconds.
- **Fast failures.** When the bus, the service or the collection is unusable, every call fails within milliseconds: a missing bus socket, no `dbus-launch`, no Secret Service, no login collection, or a locked collection with no prompter.
- **No limits in the library.** go-keyring sets no timeout on any Secret Service D-Bus call. A service that accepts a call and never answers blocks it: against the stub, Get blocked in Unlock and Set in OpenSession, both still waiting at the 12-second cap. The wait for an unlock prompt to complete also has no limit; that is source only.
- **The environment rules are policy.** With `DBUS_SESSION_BUS_ADDRESS` unset, godbus first uses `/run/user/<uid>/bus` (uid from the user database, `XDG_RUNTIME_DIR` ignored), and only then runs `dbus-launch`. So on a desktop host the D-Bus rule mainly stops headless contexts, such as cron, systemd units or SSH, from reaching the user's real session bus.
- **The probe sees a lock.** A Get of a missing item unlocks the collection first, so a locked keyring shows up in the probe. On a desktop with a prompter, that probe opens the real unlock dialog, and the dialog stays open after weg's 3-second timeout (source; not run against a real dialog).

## Decision Outcome

Accepted for Linux. macOS keeps the design's rule and is open.

**Detection on Linux, in order, in a pure `creds.Detect(env)`:**

1. `WEG_CREDENTIALS_STORE=file` or `=keyring` forces the store. A forced keyring that fails is an error, not a fallback.
2. `CI` set to anything except empty, `0`, `false` or `no`: file.
3. `SSH_CONNECTION` or `SSH_TTY` set: file. On systemd Linux an SSH login usually has a session bus address, and `ssh -X` provides a display, so the next two rules alone do not keep SSH off the seat's wallet.
4. `DBUS_SESSION_BUS_ADDRESS` empty: file.
5. Neither `DISPLAY` nor `WAYLAND_DISPLAY` set: file.
6. Otherwise one probe: Get of an item that normally does not exist, in a goroutine abandoned after 3 seconds. Not found, or a value, means keyring. Any other error, or the timeout, means file, with one stderr line such as "keyring is locked or did not answer in 3s; using the file for now".

**macOS:** forced store, then `CI`, then `SSH_CONNECTION` or `SSH_TTY` means file, then the probe. Open until run on a Mac.

**Operational rules**

- The probe runs lazily, the first time a credential is read or written in a process, never at startup. Its result is cached for the process.
- Every later Set, Get and Delete runs under its own limit (15 seconds, a chosen value, not measured) and returns a typed timeout error. A timeout is shown, never retried against the file.
- **Recorded store.** The file records which store holds each URL's secret, and `doctor` shows it. A read of a URL recorded as keyring still goes through `Detect`:
  - If `Detect` returns file without a forced store (CI, SSH, no D-Bus, no display), weg does not call the keyring. It fails with one line naming the URL and the overrides (`WEG_API_KEY` and `WEG_API_SECRET`, or `WEG_CREDENTIALS_STORE=keyring`). A headless run therefore never calls the keyring.
  - If `Detect` returns keyring, the read runs under the lazy probe, so the first keyring access in a process is bounded at 3 seconds, not 15.
- After a timeout, the abandoned goroutine and any open desktop dialog are accepted; the process exits soon after.
- `WEG_API_KEY`, `WEG_API_SECRET` and flags override both stores.
- The rules are conservative on purpose. A desktop machine reached over SSH with an unlocked wallet would work, but weg uses the file unless `WEG_CREDENTIALS_STORE=keyring` is set.

**Tests**

- `Detect`, including the recorded-store rule, is table-tested.
- A blocking fake proves the probe limit.
- A stalled Secret Service (a small Go program that owns `org.freedesktop.secrets` and whose Unlock and OpenSession sleep) proves the limit end to end.
- A real-keyring CI test on Linux uses the recipe under Evidence.

### Consequences

- The design's credentials section changes: gh's limit is 60 seconds; the `CI` value rule; an SSH rule on Linux; the probe is a lazy Get of a missing item; limits on later calls; the recorded-store rule; why the D-Bus rule exists.
- The phase 0 keyring item drops its Linux half; only macOS over SSH remains, as a macOS follow-up.
- `creds` stays the only importer of go-keyring.

## More Information

### Evidence

#### GitHub CLI

```
$ gh api repos/cli/cli/contents/go.mod -q .content | base64 -d | grep -i keyring
	github.com/zalando/go-keyring v0.2.8
internal/keyring/keyring.go: each call in a goroutine, select on time.After(60 * time.Second)
```

#### Raw library behaviour (Get, Set, Get, Delete, Get; 12-second cap per call)

| Condition | Result |
|---|---|
| Desktop session | All succeed in 1 to 7 ms; first Get matches `ErrNotFound` |
| `DBUS_SESSION_BUS_ADDRESS` unset, or `XDG_RUNTIME_DIR` unset | All succeed: the library finds `/run/user/<uid>/bus` |
| No display, or `CI=true` | All succeed: the library ignores both |
| Bus address pointing at a missing socket | Every call fails in under 1 ms |
| Container with no D-Bus | Every call fails at once: `exec: "dbus-launch": executable file not found in $PATH` |
| Private bus, no Secret Service | Instant: `org.freedesktop.secrets was not provided by any .service files` |
| gnome-keyring 50, login collection locked, no prompter | Every call fails in 2 to 4 ms |
| Stub that owns the name and never answers | `Get TIMEOUT after 12.011s`, `Set TIMEOUT after 12.011s` |

#### Probe and detection

```
$ go test ./creds -v
--- PASS: TestDetect (0.00s)
--- PASS: TestProbe (0.20s)

desktop                      detect: store=keyring; probe: <nil> after 2ms
DBUS unset                   detect: store=file reason="no D-Bus session bus"
no display                   detect: store=file reason="no display"
CI=true                      detect: store=file reason="CI is set"
container, forced keyring    probe: keyring unusable: exec: "dbus-launch": executable file not found
stalled Secret Service       detect: store=keyring; probe: keyring did not answer in time after 3.003s
forced keyring, DBUS unset   probe: <nil> after 2ms   (the library found /run/user/<uid>/bus)
```

#### Throwaway gnome-keyring for CI

```
dbus-run-session -- sh -c '
  export XDG_RUNTIME_DIR=<short dir> HOME=<dir>/home XDG_DATA_HOME=<dir>/home/.local/share
  echo -n testpw | gnome-keyring-daemon --daemonize --login
  gnome-keyring-daemon --start --components=secrets
  <test>'
```

A daemonized `--start` without `--login`, or `--login` alone, left `org.freedesktop.secrets` unowned; `--start --foreground` alone did own it. A long `XDG_RUNTIME_DIR` failed to bind the control socket, so the directory must be short.

### Not verified

- macOS: nothing was run. go-keyring v0.2.8 calls `/usr/bin/security` with no timeout, so a locked Keychain over SSH may block or fail. Cheapest check: a probe binary built for darwin, run over SSH and from Terminal.app against a locked login keychain, about 15 minutes. It also decides whether the macOS SSH rule is needed.
- The unanswered-prompt wait itself, and a real on-screen unlock dialog left unanswered (gcr-prompter or KDE's): source only. A real desktop wallet was not locked for the test.
- KDE ksecretd while locked.
- The `dbus-launch` spawn on a host that has it but no bus socket, and the daemon it would leave running: source only.
- SSH sessions on Linux: whether they carry `DBUS_SESSION_BUS_ADDRESS`, and the `ssh -X` case. Cheapest check: `ssh localhost env` and `ssh -X localhost env`, filtered for DBUS and DISPLAY. The SSH rule above makes weg's behaviour independent of the answer.
- Secret Service providers other than ksecretd and gnome-keyring 50; keyrings whose items are locked individually.
