---
status: proposed
date: 2026-12-03
decision-makers: repository owner
---

# Starting and stopping process-compose: unix socket, own process group, guarded fallbacks

Source: rebuild proposal, phase 0, where it was record 0006.

## Context and Problem Statement

The design runs process-compose under devbox in its own process group, controls it over a unix socket in `.weg/run/`, and stops it by socket or else by signalling recorded process groups, never by name. That needed the exact flags, what happens to children when the daemon dies, whether it works under devbox, and the socket path limit.

Tested on 2026-12-03 on Linux with process-compose 1.124.0 (nixpkgs) and devbox 0.22.0, with two `sleep` loops as services, and with process-compose 1.124.0 source read.

### What was established

- **Flags.** `up -U -u <path>` (env `PC_SOCKET_PATH`) serves on a unix socket with no TCP port. `down`, `process list`, `process stop` and `process logs` reach it with the same flags. `-t=false` turns the TUI off; `process list -o json` gives each child's pid.
- **Path limit.** A socket path of 107 bytes works; 108 fails to bind (Linux `sun_path`).
- **Children's groups.** Each plain child gets its own process group, equal to its pid. Processes marked `is_tty` or `is_interactive` take a code path that does not set this.
- **Daemon killed.** After SIGKILL of the daemon, quiet children survive as orphans in their own groups and the socket file stays. Recorded child groups are the only handle left.
- **`down` replies before anything has stopped.** Its handler answers "stopped" and then starts the shutdown.
- **Stale and live sockets.** At `up`, process-compose removes a dead socket file and refuses a live one ("already in use").
- **Headless mode** treats SIGHUP as shutdown (source).
- **`devbox services`** cannot be used: it forces a TCP port, keeps a global registry, and its `ls` and `stop` fail against a socket-only daemon.

## Decision Outcome

The settled part: the socket flags, `devbox run` instead of `devbox services`, a launcher in its own process group, and `down` over the socket as the first stop step. The rest of the stop procedure is proposed and is settled at the start of phase 10 (bench layout), before its services pull request. macOS is open.

**Start**

1. **Pin the binary.** The bench's `devbox.json` lists process-compose at an exact version (1.124.0, the version tested). Before `up`, weg checks `process-compose version` against that minimum.
2. **Socket path.** weg passes `.weg/run/pc.sock` relative to the project root, with the project root as the working directory, and refuses with a message naming the limit if the path it passes is over 107 bytes. No symlink fallback.
3. **Probe first.** If the socket answers, weg reports "already running" instead of process-compose's fatal log line.
4. **Launch.** `devbox run -q -- process-compose up -t=false -U -u <sock> -f <file>`, from Go, in its own process group, with stdin from `/dev/null`, stdout and stderr to a file in `.weg/run/`, and `PC_LOG_FILE` there too. Never `up -D`, which re-execs into a new session and leaves the recorded group.
5. **Record handles.** The launcher's pid, which is its group id, is the first handle, with its start time (field 22 of `/proc/<pid>/stat`) and `/proc/sys/kernel/random/boot_id`. A pid file written inside `devbox run` is not process-compose's own pid and is not used.
6. **Child groups.** Read from `process list -o json` once after readiness (all processes Running or Completed), and refreshed by every weg command that reaches the socket, each with its start time. A pid of 0 is recorded as pending. Processes started or restarted after the last refresh are not covered by the orphan fallback.
7. **No terminal processes.** weg-generated configs never set `is_tty` or `is_interactive`.

**Stop, in order**

1. `process-compose down -U -u <sock>`, with its own short timeout. Then wait, with a timeout, until the socket file is gone and the launcher group and every recorded child group report no such process. Only then is the bench reported stopped.
2. If `down` fails, times out, or the wait expires: SIGTERM to the launcher group, wait, then SIGKILL, each only after the pid-reuse guard passes.
3. Then each recorded child group still alive: SIGTERM, wait, SIGKILL, each only after the guard passes.

**Pid-reuse guard, required before every fallback signal.** `kill(-pgid, 0)` alone is never enough.

- The boot id must match the recorded one, and the group leader's start time must match the recorded start time.
- When the leader is gone but the group still has members (seen when devbox is killed and process-compose lives on), weg reads the members from `/proc/*/stat`. It signals only if every member started at or after the recorded start time in the same boot. Otherwise the group is reported as ambiguous, with its members, and is not signalled.

**Never** `devbox services`, and never selection by process name. A stale socket file is left to process-compose, which removes it at the next `up`; removing it in weg is optional cleanup.

### Consequences

- The design's lifecycle text changes: `stop` waits for exit after `down`, the guard is mandatory, and the child-group record has a defined refresh and a stated gap.
- Recording child groups is required, not optional: quiet servers such as Redis and MariaDB are exactly the children that survive a dead daemon.
- Logs and `process list` are available to weg's own commands over the socket.

### Confirmation

To be settled in phase 10, before the services pull request:

- **The exact start command in a real project:** run `devbox run -q -- process-compose up -t=false -U -u .weg/run/pc.sock -f <file>` in a bench whose `devbox.json` has real packages and a pinned process-compose. Pass: the pinned version is the one that runs, and the relative socket path binds.
- **Terminal close:** `weg start` followed by closing the terminal leaves the bench running. Compare a new session (`Setsid`) with a new process group (`Setpgid`) for the launcher; both give a group id equal to the launcher's pid.
- **Stop timing with real services:** `stop` returns only after MariaDB and Redis have exited. Decide whether `up --ordered-shutdown` is used so MariaDB stops after the processes that use it.
- **The guard:** run it, including the leader-gone case, and a recorded group whose number has been reused by an unrelated process.
- **Python services and a dead daemon:** whether `bench serve` and the workers survive SIGKILL of the daemon. Noisy test children died with it, from SIGPIPE by inference; Python ignores SIGPIPE by default.
- **A child that ignores SIGTERM** under `down`.

Two containment options were not evaluated and stay open: a `systemd-run --user --scope` or cgroup handle, and an inherited marker such as `WEG_BENCH_ID` read from `/proc/<pid>/environ`. Linux abstract sockets were not evaluated either.

## More Information

### Evidence

#### Socket path limit

```
len=107  -> runs, socket created
len=108  -> exit=1  ERR listen unix <dir>/a.sock: bind: invalid argument
```

A client given a too-long path reports "connect: invalid argument".

#### Stop over the socket

```
$ process-compose process stop a -U -u run/pc.sock   -> Successfully stopped: 'a'
$ process-compose down -U -u run/pc.sock             -> real 0m0.024s; daemon, both children and socket gone
```

The 24 ms reflects `sleep` children, which exit at once on SIGTERM.

#### Daemon killed

```
(SIGKILL to the daemon; quiet children)
<pid> ppid=<subreaper> pgid=<pid>  sh -c while true; do sleep 7; done
<pid> ppid=<subreaper> pgid=<pid>  sleep 7777
client: connection refused (exit 1); socket file still present
kill(-pgid,0) -> <nil>; kill -<pgid> 15 -> <nil>; then kill(-pgid,0) -> no such process
```

Orphans were reparented to a subreaper, not necessarily pid 1.

#### Under devbox

`devbox run -q -- <absolute path>/process-compose up ... -U -u ...` started the daemon in the launcher's group, and `process list` over the socket worked. The test project had no packages, so the binary found on the `PATH` inside devbox was not observed. After SIGKILL of the devbox process alone, process-compose and its children kept running and `down` over the socket still worked. SIGTERM to the launcher group was reported as stopping everything; that output was not kept.

```
devbox services up -b --pcflags=-U --pcflags=-u=<sock>
  -> starts, but adds -p <port> and registers pid and port in devbox's global process-compose.json
devbox services ls -> dial tcp [::1]:<port>: connection refused
```

### Not verified

- macOS: the `sun_path` limit (expected 104 bytes, 103 usable), `ps` and start-time equivalents, and orphan reparenting.
- Which release introduced the socket flags: one search result names v1.2.0, unconfirmed against release notes. devbox's own pinned 1.122.0 was seen accepting `-U -u`.
- `process logs -f` (follow mode) produced no readable output under a timeout.
- `devbox run` under a different login shell.
