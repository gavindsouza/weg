---
status: accepted
date: 2026-12-07
decision-makers: repository owner
---

# Shell access on the rebuilt tree

Source: rebuild proposal, phase 9.

## Context and Problem Statement

`weg api`, `weg doc`, `weg doctype`, `weg db`, `weg py`, `weg exec` and `weg bench` were legacy commands that built Python source with string formatting, mixed notes into standard output, and decided ad hoc whether they ran on a local bench or a remote site. Phase 9 rebuilds them as strict code on the layered tree. This record settles how a command picks its target, what is local only, what is safe by default, and where the rebuilt tree departs from the proposal.

## Decision Outcome

1. **Target order.** `--url`, then the export the working directory is in, then the local bench and its site. A remote target is reached through `frappe/target` (layer 4), which uses `remote/site` and `creds` over REST ([0009](0009-rest-only-remote-access.md)); a local one through the helper ([0015](0015-helper-replies-on-fd-3-or-a-reply-file.md)). A remote target prints `Using <url>` on stderr.
2. **Local-only commands.** `db query`, `db console`, `py`, `exec` and `bench` refuse `--url` with a usage error (exit 2). A remote site has no SQL, Python or shell access over REST.
3. **Read-only SQL by default.** `db query` runs in a read-only transaction that is rolled back; a statement that writes fails with exit 3. `--write` commits it.
4. **`--allow-delete` for `doc delete`.** On a terminal the command asks; without one it exits 3 and runs nothing unless the flag is given. This is the flag `remote push` already uses.
5. **Tracebacks behind a per-command `--debug`.** The legacy root owns `-v` until phase 13, so the rebuilt commands cannot read it. Frappe errors show their exception type and message; `--debug` adds the traceback.
6. **`-o` is not honoured.** The rebuilt commands, including the remote ones, take `--json` and `--jq` as the output contract of [0006](0006-output-and-exit-code-contract.md) says. The legacy root keeps `-o` until phase 13 removes it, so `weg -o json remote status` prints text.
7. **Package names.** The commands live in `internal/cli/doc`, `internal/cli/db` and `internal/cli/shell` (call, py, exec, bench) rather than one `internal/cli/frappe`. Each group is its own component, mounted through the legacy root as the remote commands are, and the Factory holds only stdlib-typed fields so that `internal/cli` gains no dependency path the base lacked ([0004](0004-gate-files-compared-against-the-base-branch.md)).
8. **`doc rename` and `doc schema` are not built.** Renaming is `weg call frappe.client.rename_doc`; a doctype's definition is `weg doc get DocType <name>`. Neither earned a verb of its own.
9. **The `Foreground` exception in `run`.** `db console`, `bench` and `exec` hand the terminal to the child. `run.Cmd.Foreground` puts the child in its own group as the terminal's foreground group when standard input is weg's terminal, and weg takes the terminal back afterwards. It is an exception to `run`'s rule that a child never owns the terminal. `Stream` refuses it.

### Consequences

* Good, because every shell-access command prints data on stdout only and exits by the same codes.
* Good, because arguments travel as data and never as Python source.
* Bad, because the commands that read `-o` or `-v` in the legacy root have to be reached through per-command flags until phase 13.
* Bad, because a bench kept directly in `.weg/` is not found until phase 11 re-initialises it.

### Confirmation

The acceptance scripts for doc, call, db query, py, exec and bench; the helper's pytest suite; and the real-Frappe job on v15 and v16 (`scripts/real-frappe.sh`). `legacy.txt` holds no phase 9 entry.

## More Information

See [shell access](../shell.md) for the user-facing description.
