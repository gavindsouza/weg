---
status: accepted
date: 2026-12-08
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

Accepted at the start of phase 10 (bench layout), on 2026-12-08, with the amendments below. Where an amendment and the text it names differ, the amendment holds. macOS is open.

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

### Amendments at phase 10 (2026-12-08)

The flags were checked again against process-compose 1.124.0 before phase 10 built on them (evidence below, under "Re-check at phase 10"). These amendments are part of the accepted decision.

1. **Socket path (replaces start step 2).** The socket is the absolute path `<bench>/.weg/run/pc.sock`, passed to every call. A relative `-u` binds against process-compose's own working directory, and a client that passes the same relative path from another directory gets "no such file or directory", so the relative form is dropped. When the absolute path is longer than the platform limit (107 bytes on Linux, from `sun_path`; 103 on darwin), weg uses `<XDG_RUNTIME_DIR or os.TempDir()>/weg-<uid>/<first 16 hex digits of sha256(bench root)>.sock`. That directory is created with mode 0700, and weg refuses it if another uid owns it. The chosen path is recorded in `.weg/run/procs.json`, so stop and status reach the same socket. weg refuses with a message naming the limit only when the fallback path is too long as well. This replaces "refuse, no symlink fallback": the phase requires that a bench in a deep directory can still start.
2. **New session (amends start step 4).** The launcher starts in a new session (`setsid`, through a new `run.Cmd.Session` field) with stdin from `/dev/null`. It has no controlling terminal, so closing the terminal that ran `weg start` cannot send it a hangup, which headless process-compose would treat as shutdown. Its pid is its process group id and its session id. This settles the `Setsid` against `Setpgid` comparison in favour of `Setsid`.
3. **Launch command (replaces the command in start step 4).** `devbox run -q -c <bench> -- process-compose up -t=false -U -u <sock> -f <bench>/.weg/run/process-compose.yaml --ordered-shutdown`. A bench without a `devbox.json` runs `process-compose` from `PATH` with the same arguments; the services tests use that form. `--ordered-shutdown` exists in 1.124.0 (a global flag), and the re-check showed that with it a dependant gets SIGTERM and exits before its dependency is signalled, while without it both are signalled together. The generated config makes the app services depend on MariaDB and Redis, so the databases stop last.
4. **Process records (replaces where start step 5 keeps them).** Records live in `.weg/run/procs.json`, written only by `internal/files/procs` and locked by `.weg/run/procs.lock`. They hold the socket path, the launcher and each child: pid (equal to its group id), start time (field 22 of `/proc/<pid>/stat`) and boot id. `.weg/state.json` holds no process records.
5. **Stop order and guard** are kept as written. On macOS start times are not read, so the guard never passes: no fallback signal is sent, and stop reports the groups it could not verify and exits 1. This is a macOS-only gap.
6. **Logs (amends the third consequence).** Each process writes to `.weg/run/logs/<name>.log` through `log_location`, with `log_configuration: {flush_each_line: true}` on the process. `weg logs` reads those files, because `process logs -f` gave no readable output in phase 0. The re-check found that each line is a JSON object with a `message` field, and that without `flush_each_line` nothing reaches the file until shutdown.
7. **Version change.** The version change ([0014](0014-change-frappe-version-through-sync.md)) stops the app services with `process stop <names>` over the socket. `process stop` takes several names; `process start` takes one per call. Stopping every process ends the daemon unless `up` had `--keep-project`, which weg does not pass; the version change leaves MariaDB and Redis running, so the daemon stays up.
8. **Pinned version (amends start step 1).** The pinned process-compose version (1.124.0) lives in `internal/frappe/compat/versions.toml`, the one home of version literals. weg writes it into the bench's `devbox.json` and checks `process-compose version` against it before `up`.
9. **Start over a dead daemon (amends start step 3).** A socket that does not answer is not enough to launch. Under the record's lock, `start` checks every recorded group; one that has members and passes the guard is still this bench's, such as the orphans of a killed daemon or the launcher of a `start` running at the same time, and `start` refuses, names them and points to `stop`. Replacing the record would lose the only handle on them. Groups that are gone or fail the guard are dropped with the old record. The lock is held from that check until the new launcher is recorded, so two starts cannot both launch.
10. **Watcher and override file (amends the launch command of amendment 3).** The generated file keeps the legacy process set, the asset watcher (`watch`) included; the version change stops it with the other app services. The bench's own `process-compose.override.yaml` is passed as a second `-f` when it exists, and `start --no-watch` adds a last `-f .weg/run/no-watch.yaml` that sets `disabled: true` on `watch`. process-compose 1.124.0 merges later `-f` files over earlier ones field by field; it rejects the legacy `includes:` key as unknown and ignores it, so the override file the legacy generator listed there was never read. The generated file stays the same with or without `--no-watch`, so sync does not see it as out of date.

### Consequences

- The design's lifecycle text changes: `stop` waits for exit after `down`, the guard is mandatory, and the child-group record has a defined refresh and a stated gap.
- Recording child groups is required, not optional: quiet servers such as Redis and MariaDB are exactly the children that survive a dead daemon.
- `process list` is available to weg's own commands over the socket. Logs are read from files (amendment 6).
- A bench whose path is too long for a socket keeps its socket outside the bench, in a per-user directory (amendment 1).

### Confirmation

- **The `internal/services` tests,** with real child processes (`sleep` and the like) in temp dirs and the `PATH` form of the launch command, no host services: `stop` returns only after every recorded group has exited; with the socket gone, `stop` leaves no process of the bench and sends no signal to a second bench's processes; a recorded group whose number was reused by an unrelated process is not signalled, nor is a group whose leader is gone and whose members are older than the record; a child that ignores SIGTERM is killed only after the guard passes; `start` survives its controlling terminal closing (a pty test); a bench path over the limit gets the hashed fallback socket.
- **Greps in the phase gate:** process-compose is only ever invoked with `-U -u`, `devbox services` appears nowhere, and no code selects processes by name or command line.
- **`scripts/real-frappe-bench.sh`,** in one throwaway container: the devbox launch command with the pinned version, `stop` returning only after MariaDB and Redis have exited under `--ordered-shutdown`, the socket-killed case with `bench serve` and the workers, and a second bench in the same container left running.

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

#### Re-check at phase 10 (2026-12-08)

Run on Linux with `nix shell nixpkgs#process-compose`, two `sleep 300` children, the compose file in a scratch directory and the sockets in a temp directory under `$XDG_RUNTIME_DIR`. Only processes the check started were signalled, and every one was gone at the end. devbox was not run on the host.

```
$ process-compose version
Version:        v1.124.0
Commit:         f471d83
Date (UTC):     2026-10-26T23:37:41Z

$ process-compose up --help
Usage:
  process-compose up [PROCESS...] [flags]        trailing process names start those and their dependencies
      --keep-project             keep the project running even after all processes exit
Global Flags:
      --ordered-shutdown     shut down processes in reverse dependency order
  -u, --unix-socket string   path to unix socket (env: PC_SOCKET_PATH)
  -U, --use-uds              use unix domain sockets instead of tcp

process stop [PROCESS...]   process start [PROCESS]   process list -o json|wide   down
up --dry-run with a per-process log_location   -> Validated 2 configured processes, rc=0
```

```
up -t=false -U -u /run/user/1000/wegpc.FQs72o/abs.sock (launched with setsid, cwd = scratch dir)
process list -o json (client cwd /) -> [{"name":"a","status":"Running","pid":268127},{"name":"b","status":"Running","pid":268126}]
launcher pid=268105 pgid=268105 sid=268105
child pid=268127 pgid=268127; child pid=268126 pgid=268126
down (client cwd /) -> rc=0; launcher gone; socket removed

up -U -u run/pc.sock (cwd = temp dir) -> bound at <temp dir>/run/pc.sock, nothing beside the compose file
client -u run/pc.sock from the launch cwd   -> ["a","b"]
client -u run/pc.sock from another cwd      -> dial unix run/pc.sock: connect: no such file or directory, rc=1

len=108 -> ERR listen unix <temp dir>/xxx...xxx.sock: bind: invalid argument
len=107 -> bound
```

```
process stop a      (of a, b)          -> daemon alive
process stop a b    (no --keep-project) -> daemon exited after stopping every process
process stop a b    (--keep-project)    -> daemon alive; process start a -> a Running, b Completed

--ordered-shutdown, "app" depends_on "db", each child logs SIGTERM and its exit 0.5 s later:
  without: app term, db term, db exit, app exit
  with:    app term, app exit, db term, db exit

log_location, default         -> {"level":"info","process":"c","replica":0,"message":"hello from c"}, written at shutdown
  with flush_each_line: true  -> the same line within 0.5 s
  top-level log_configuration -> no effect on the per-process file
  disable_json + no_metadata  -> "<nil> INF hello from b"
```

### Not verified

- macOS: the `sun_path` limit (expected 104 bytes, 103 usable), `ps` and start-time equivalents, and orphan reparenting.
- Which release introduced the socket flags: one search result names v1.2.0, unconfirmed against release notes. devbox's own pinned 1.122.0 was seen accepting `-U -u`.
- `process logs -f` (follow mode) produced no readable output under a timeout. weg no longer depends on it (amendment 6).
- `devbox run` under a different login shell.
- The devbox launch command with a pinned process-compose in a bench with real packages; the real-Frappe bench run confirms it.
