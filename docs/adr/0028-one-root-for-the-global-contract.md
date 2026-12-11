---
status: accepted
date: 2026-12-09
decision-makers: repository owner
---

# One root for the global contract

Source: rebuild proposal, phase 12.

## Context and Problem Statement

Until phase 12 the commands were rebuilt but the root was not. The legacy root owned `-o`, `-v`, `-C`, `--log-level`, `--debug-categories`, `--config` and `-y`, mounted the rebuilt groups through a bridge in `internal/cli`, and printed errors its own way. The rebuilt commands could not read the legacy flags, so each had its own `--debug` and its own JSON error helper. This record settles the finished root and the global contract it owns. It completes [0002](0002-rebuild-in-place-behind-a-legacy-list.md) and amends [0006](0006-output-and-exit-code-contract.md).

## Decision Outcome

1. **One root, a component above the groups.** `internal/cli/root` builds the cobra root and mounts every command group directly: no `sync.Once`, no legacy command tree. It is its own component at the top of layer 7, below `cli`, which builds the real Factory, runs the root and turns the outcome into the exit status; only `main` imports `cli`. A new component keeps the root out of the existing packages' dependency lists, so the gate comparison has nothing to loosen. The legacy `cmd` package and every package that only it used are deleted.
2. **One gate rule changed.** `scripts/gate-compare.sh` used to treat a component whose base list named a component with `anyProjectDeps` (the legacy component) as already reaching every package, and so rejected a root that depends on a component new in the change. It now judges only the new component's own flags and vendor use for such a dependency, and a direct dependency on an existing component still fails. Once no base component lists an `anyProjectDeps` component, the rule does nothing. The change loosens nothing that remains in force and needs code-owner sign-off, as every gate-file change does.
3. **Global flags kept: `-C`, `-q`, `-v`.** `-C <dir>` changes directory before any command looks for its project, and `weg bench` never forwards it to Frappe. `-q` drops progress, notes and warnings; data and failures still print. `-v` (and `-vv`, which is the same) turns on `--debug` for the command that has it. The root parses the flags given before the subcommand itself, so a command that takes its arguments unparsed never receives them.
4. **Global flags removed: `-o`, `--log-level`, `--debug-categories`, `--config` and the global `-y`.** There is no global `-o`; output format is each command's `--json` and `--jq`, and `weg -o json ...` is a usage error. Confirmations are the per-command destructive flags of [0025](0025-local-environment-on-the-rebuilt-tree.md).
5. **One JSON error shape, printed by the root.** A command run with `--json` or `--jq` that fails prints `{error, code, retryable}` on stderr and nothing on stdout; any other failure prints `Error:` and an optional `Hint:` as text. Commands return errors and never print them. This supersedes item 5 of [0025](0025-local-environment-on-the-rebuilt-tree.md), and the per-command `cmdutil.JSONError` helper is gone. `self` and `completion` have no `--json`.
6. **Usage errors exit 2.** An unknown command, an unknown flag, a wrong argument count, a missing required flag, a conflicting flag group, a failed `-C` and an unknown subcommand of a group all exit 2. Exit codes stay 0, 1, 2, 3 and 130, and the child's own status passes through for `bench`, `exec`, `py` and `test`.
7. **Completion for bash, zsh and fish.** `weg completion <shell>` prints cobra's own script and writes no file. `--site` completes from the project's configuration; nothing reaches the network or a site.
8. **`version` prints text by default**, in the same form on and off a terminal. `--json` prints `version`, `commit`, `build_date`, `go_version` and `platform`. `self` keeps only `install-tools`; `self update` belongs to the release work and has no stub.
9. **The lists stay empty.** `legacy.txt` and `acceptance/testdata/xfail.txt` hold no entry, and the mechanisms stay: adding an entry to either fails `scripts/gate-compare.sh`, so an exemption cannot return without the owner's review.

### Consequences

* Good, because the contract is written once, in one package, and a new command gets it by being mounted.
* Good, because every gate runs strict over the whole module with no exclusion.
* Good, because `-C` no longer reaches Frappe through `bench`.
* Bad, because scripts that used `-o json`, `--log-level` or `--config` break and must move to `--json` and `-v`.
* Bad, because `gate-compare.sh` carries a rule that no longer has anything to apply to.

### Confirmation

Acceptance scripts for usage errors, one JSON-error script covering every command group, `-C` with `bench`, the removed flags, `version` and completion for the three shells. A help golden for every command. `legacy.txt` and `xfail.txt` empty, checked by `make check`.

## More Information

See [CLI conventions](../CLI_CONVENTIONS.md) and [architecture](../architecture.md).
