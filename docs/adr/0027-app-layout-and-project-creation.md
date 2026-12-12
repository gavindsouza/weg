---
status: accepted
date: 2026-12-09
decision-makers: repository owner
---

# App layout and project creation

Source: rebuild proposal, phase 11.

## Context and Problem Statement

Phase 10 rebuilt the local commands for the bench layout and refused the app layout, where the app repository is the project and the bench is hidden. Project creation (`new`, `init`, `bootstrap`, `convert`, `scaffold`) and the toolchain installer were still the legacy code, which built Python, shell and TOML by string concatenation and ran installers with ambient side effects. This record settles the app layout, the creation commands and the toolchain on the rebuilt tree.

## Decision Outcome

1. **Where things live.** In both layouts state, run files and backups sit under the project root's `.weg/` (`state.json`, `run/`, `backups/`, `test/`), and `.weg/.gitignore` keeps them out of git. In the app layout the bench is `.weg/bench/`, and the app is linked into `apps/<module>`, not cloned. Every local command works in both layouts; the phase 10 refusal is gone.
2. **Old layout.** A `.weg` that holds `weg.toml`, `apps/`, `sites/` or `devbox.json` directly was made by an older weg. The commands exit 2 with code `old_layout` and a message naming `weg init`; nothing migrates silently. `init` moves the old `.weg` to `.weg/old` after the user agrees (or with `--yes`), keeps the app's code, history and `pyproject.toml`, and leaves the old sites and databases behind.
3. **Legacy state.** An old-format `.weg/state.json` is refused with a remedy. `init` renames it to `.weg/state.legacy.json` and the sync that follows records the bench afresh; the file is never converted.
4. **Toolchain.** `internal/toolchain` (layer 4) installs devbox and uv at the versions and SHA-256 digests in `pins.json` into `$XDG_DATA_HOME/weg/tools/bin` (default `~/.local/share/weg/tools/bin`), through `run.Runner` and an injected downloader, so unit tests use no network. A digest mismatch refuses the install. weg puts that directory first on its own `PATH` only, never edits shell rc files and never runs `sudo`. Nix is only checked: weg prints the official installer command and never runs it.
5. **Templates.** Generated files (`weg.toml`, `pyproject.toml` with its `[tool.weg]`, `.gitignore`, the module, the test and the CI workflow) come from embedded `text/template` files with `[[ ]]` delimiters, so the Python, YAML and TOML braces stay literal, and `missingkey=error`. Each template has a golden test. No Go file builds those formats by concatenation.
6. **Commands.** `weg new <name>` makes the app layout, `--bench` the bench layout; `--frappe`, `--site`, `--title`, `--author`, `--email`, `--license`, `--no-ci`, `--no-sync`, `--yes`, `--json` and `--jq` answer every prompt, and prompts appear only on a terminal. `weg init [dir]` adopts an app repository, a bench, an old `.weg` bench or an existing project, with `--app`, `--bench`, `--frappe`, `--site`, `--no-sync`, `--yes`, `--json` and `--jq`. Both end by running the same reconcile as `sync`. `bootstrap`, `convert` and `scaffold`, and `create` and `run`, are dropped: `new` and `init` replace them, and a layout is chosen when a project is made, not switched.
7. **Test.** `weg test` exits with the test run's own status; output goes to stderr. `--frappe 15,16` runs against kept benches under `.weg/test/<major>/` as recorded in [0026](0026-test-against-several-frappe-versions-in-kept-benches.md).
8. **FRAPPE_BENCH_ROOT is set.** Frappe's `get_bench_path` (`frappe/utils/__init__.py`, version-15 line 572, version-16 line 614) returns `FRAPPE_BENCH_ROOT` first and otherwise derives the path from where `frappe` really lives. A frappe linked by path would name another bench, so every helper launch (`doc`, `call`, `py`), every service process and every bench command carries it set to its own bench.
9. **CI workflow kept for app projects.** A new app gets `.github/workflows/ci.yml` running its tests on the supported Frappe versions; `--no-ci` leaves it out. A bench has none.

### Consequences

* Good, because one reconcile serves both layouts and `new` and `init` cannot drift from `sync`.
* Good, because the installer is checksummed, confined to one prefix and testable without a network.
* Bad, because an old bench is re-initialised, not converted, and its sites and databases do not carry over.
* Bad, because there is no switch between layouts; a project is remade to change one.

### Confirmation

Acceptance scripts for `new`, `init` and `test` in both layouts against the fake shims; the `internal/toolchain` tests, including a tampered download; the `internal/scaffold` goldens; `legacy.txt` holds no phase 11 entry. The real-Frappe script builds both layouts on v16 and the app layout on v15.

## More Information

See [getting started](../getting-started.md), [the toolchain](../toolchain.md) and [testing](../test.md). Supersedes item 8 of [0025](0025-local-environment-on-the-rebuilt-tree.md).
