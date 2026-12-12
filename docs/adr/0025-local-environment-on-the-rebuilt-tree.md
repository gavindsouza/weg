---
status: accepted
date: 2026-12-08
decision-makers: repository owner
---

# Local environment on the rebuilt tree

Source: rebuild proposal, phase 10.

## Context and Problem Statement

`weg sync`, `start`, `stop`, `restart`, `status`, `add`, `remove`, `update`, the `app`, `log` and `site` groups and `doctor` ran on a state file, a diff engine and a process runtime that mixed decisions with side effects. Phase 10 rebuilds them for the bench layout as strict code. This record settles how the pieces fit, which commands are gone, and where the rebuilt tree departs from the proposal. Process-compose and the Frappe version change are settled in [0016](0016-process-compose-on-a-unix-socket.md) and [0014](0014-change-frappe-version-through-sync.md).

## Decision Outcome

1. **Reconcile model.** `internal/env` (layer 6) reads the typed config and the recorded state, probes the bench and computes a plan as data: ordered steps, each with an id and a reason. Printing and applying work from that data, so `--dry-run` and `--json` show exactly what apply would do, and a second `sync` right after a successful one plans nothing.
2. **Kept, not dropped.** A site or app removed from `weg.toml` is never dropped by `sync`. The plan lists it as kept with the command that drops it. Only the explicit command (`site drop`, `remove`) deletes it, and a dropped site is forgotten from state.
3. **State ownership.** `internal/files/state` owns `.weg/state.json`: it is read and written there only, through `Update` under a lock. The lock lives in `.weg/run/state.lock`, outside tracked paths. The legacy state file is refused with a config error, never converted.
4. **One package per command group.** `internal/cli/env` (sync, add, remove, doctor), `internal/cli/services` and `internal/cli/site` each have their own package with `NewCmdX(f, runF)` constructors, mounted through the legacy root as in [0024](0024-shell-access-on-the-rebuilt-tree.md).
5. **Per-command JSON error (superseded by [0028](0028-one-root-for-the-global-contract.md)).** The rebuilt local commands print one JSON error object on stderr under `--json`. The root's shared shape lands in phase 13 and replaces this.
6. **Destructive flags.** `site drop` and `site uninstall-app` take `--destroy`, `site restore` onto an existing site takes `--overwrite`, and `remove` takes `--yes`. Without the flag a terminal is asked, and a script exits 3 and changes nothing.
7. **Dropped commands.** The `app` group, `log` (now `logs`), `update` (now `sync --update`), `site config`, `site hosts`, `site password` and `sync --destroy` are deleted. [Sites](../sites.md) lists their replacements.
8. **App layout refused until phase 11 (superseded by [0027](0027-app-layout-and-project-creation.md)).** The rebuilt commands exit 2 on a directory whose files sit directly in `.weg/`. The bootstrap wizard's environment step is cut: it prints a note on stderr that the hidden bench is set up by the rebuilt `init`, and every prompt and golden stays as it was.
9. **Process-compose in the dev shell.** The flake provides `process-compose`; weg's own tests and the acceptance shims use it or a fake, never one from the host.
10. **Logs read from files.** `weg logs` reads `.weg/run/logs/<service>.log` and never asks a process.
11. **Doctor rebuilt early.** `doctor` belongs to the local environment's checks and shares its probes, so it is rebuilt here and `cmd/doctor.go` leaves `legacy.txt` with the other phase 10 entries.

### Consequences

* Good, because a plan can be reviewed before it runs and tested without a bench.
* Good, because nothing is ever deleted as a side effect of an edit to `weg.toml`.
* Bad, because the app layout has no local commands until phase 11.
* Bad, because the error shape of the local commands changes again in phase 13.

### Confirmation

The acceptance scripts for sync, start, stop, status and doctor against the fake shims; the `internal/env` and `internal/services` tests; the real-Frappe job. `legacy.txt` holds no phase 10 entry.

## More Information

See [the local environment](../local.md), [services](../services.md) and [sites](../sites.md).
