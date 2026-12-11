# Services

The app layout and the bench layout are described in [getting started](getting-started.md#pick-a-layout).

`weg start`, `weg stop`, `weg restart`, `weg status` and `weg logs` run a bench's processes: MariaDB, Redis, web, socketio, the workers, the scheduler and the asset watcher. This page says what each command does, where weg keeps what it needs, and what `stop` guarantees.

These commands work on a bench layout, a directory with `weg.toml`, and on an app layout, an app repository whose `pyproject.toml` has `[tool.weg]` and whose bench lives in `.weg/bench/`. A bench an older weg made directly in `.weg/` makes them exit 2 with code `old_layout` and the message in [the local environment](local.md), which starts ``<root>/.weg holds a bench made by an older weg, with its files directly in .weg/. ... Run `weg init` in <root> to re-initialise ...``.

## Commands

```sh
weg start                     # every service, in the background
weg start web worker          # only these, with what they depend on
weg start --no-watch          # every service but the asset watcher
weg stop                      # every service; returns once all have exited
weg restart                   # stop, then start
weg restart web               # only web, over the running process-compose
weg status                    # sites, apps and services, as text
weg status --json             # the same as one JSON object
weg status --jq '.services.processes[].name'
weg logs web                  # the last 100 lines of web's log
weg logs                      # every log, each under a "==> name <==" header
weg logs worker -n 20 -f      # the last 20 lines, then new lines until Ctrl-C
```

- **`start`** writes `.weg/run/process-compose.yaml` from `weg.toml` and starts process-compose on the bench's unix socket. It waits until every process runs, records their process groups and exits 0. When the services already run, it starts those that are stopped (only the named ones, with names), so after a `sync`, which leaves MariaDB and Redis alone running, `start` starts the rest. Otherwise it prints a note and exits 0. `--no-watch` leaves the asset watcher (`bench watch`, which rebuilds JS and CSS as you edit) off, on `start` and on `restart`.
- **When process-compose was killed**, the processes it started may still run on their own. `start` then refuses, names them and exits 1, because launching a second process-compose over them would fight them for the database files and ports. `weg stop` stops them (see below); `weg start` works again after it.
- **`stop`** brings every process down and returns only once they have all exited (see below). When nothing of the bench runs, it prints a note and exits 0.
- **`restart`** with names stops and starts only those processes; the databases and the rest keep running. Without names it is `stop` followed by `start`, which also picks up a changed `weg.toml`.
- **`status`** reports the Frappe version, the default site (the site with `default = true`, else the only site), each site and whether `sites/<name>/site_config.json` exists, each app and whether `apps/<name>` exists, and the services. The text form is the same on a terminal and off one; `--json` gives `context`, `path`, `bench_dir`, `frappe`, `default_site`, `apps`, `sites` and `services`, with every list present even when empty. When the daemon no longer answers, `services.running` is false. A recorded process whose group still runs, checked against its recorded start time and boot, is listed as `Orphaned` and the text form says "<n> processes of a stopped daemon still run; weg stop ends them".
- **`logs`** reads `.weg/run/logs/<service>.log`. `-n` sets how many lines of each log print first (default 100, 0 for none); `-f` then polls for new lines every 200 ms. A log that is truncated or replaced prints again from its start.

`weg log` is gone; `weg logs` replaces it.

## Your own changes: process-compose.override.yaml

A `process-compose.override.yaml` at the bench root is merged over the generated file each time `start` launches process-compose: a process it names gets the fields it sets, and a process only it names is added. `start` prints a line when it merges one.

```yaml
# process-compose.override.yaml
processes:
  web:
    environment:
      - GUNICORN_WORKERS=4
  watch:
    disabled: true            # never run the asset watcher
  mailhog:
    command: mailhog          # a process of your own
```

A process you add is recorded and stopped like the generated ones. Leave out `is_tty`: process-compose gives such a process no group of its own, and `stop` stops a bench by its groups.

## Output and exit codes

`start`, `stop` and `restart` print nothing on stdout: their progress and notes go to stderr, and `-q` silences them. `status` and `logs` print their data on stdout and nothing else. With `status --json`, an error is printed on stderr as `{"error", "code", "retryable"}`.

Exit codes are 0 for success, 1 for a failure, 2 for a usage error (an unknown service name, a negative `-n`, a bench an older weg made directly in `.weg/`) and 130 when Ctrl-C interrupts the command. Ctrl-C at `start` interrupts the wait, not the services: what has started keeps running, and `weg stop` stops it.

## Where things live

Everything a run needs is under `.weg/run/` in the bench:

| Path | What it is |
|---|---|
| `.weg/run/pc.sock` | process-compose's unix socket |
| `.weg/run/process-compose.yaml` | the generated process list |
| `.weg/run/no-watch.yaml` | written by `start --no-watch`, merged last to switch the watcher off |
| `process-compose.override.yaml` | your own changes, merged over the generated list (optional) |
| `.weg/run/procs.json` | the recorded process groups, with their start times and boot id |
| `.weg/run/logs/<service>.log` | one log per process |
| `.weg/run/process-compose.out`, `.weg/run/process-compose.log` | process-compose's own output and log |

process-compose listens only on the unix socket, never on a TCP port, and every call weg makes to it carries `-U -u <socket>`. A socket path longer than the system allows (107 bytes on Linux, 103 on macOS) moves to `$XDG_RUNTIME_DIR/weg-<uid>/<hash>.sock` (else `$TMPDIR`, else `/tmp`), named by a hash of the bench path, in a directory only you can enter. MariaDB and Redis listen on unix sockets too. devbox's own `services` commands are not used.

When the bench has a `devbox.json`, process-compose runs inside `devbox run`, so the version pinned there is the one used. weg refuses a process-compose older than the version it pins.

## What stop guarantees

`stop` asks process-compose to go down over the socket. It then waits, up to 30 seconds, until the socket file is gone and every recorded process group has exited. Only then does it remove `.weg/run/procs.json` and return.

When process-compose does not answer, for example because it was killed, or does not finish in time, `stop` signals the recorded groups itself: the launcher's group first, then each process's group, SIGTERM and then SIGKILL after a 10 second grace period. So a bench whose process-compose died still stops completely.

Before each of those signals, weg checks that the group is still the one it started: the same boot, and a group leader with the start time weg recorded. When the leader is gone, every remaining member must have started after the recorded time. A group number the system has since reused for something else fails that check and is never signalled. `stop` lists such a group with its members and exits 1, so you can look at it yourself.

## Never by name

weg never picks a process by its name or its command line. It acts only on the process groups it recorded for this bench, after the check above. Two benches on one machine never stop each other's processes, and a MariaDB or Redis that weg did not start is never touched.

## Closing the terminal

process-compose starts in a session of its own, without a controlling terminal. Closing the terminal that ran `weg start`, or logging out of an SSH session, leaves the services running. `weg stop`, from any terminal, stops them.

[ADR 0016](adr/0016-process-compose-on-a-unix-socket.md) records why the services run this way.
