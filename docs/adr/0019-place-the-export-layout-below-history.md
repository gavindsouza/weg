---
status: accepted
date: 2026-12-04
decision-makers: repository owner
---

# Place the export layout below the history engine

Source: rebuild proposal, phase 4, which moves the export's path rules and file writes into `remote/export`. Supersedes [0003](0003-seven-layers-and-confinement-gates.md) for the layer list only.

## Context and Problem Statement

Record 0003 puts `remote/export`, `remote/history` and `remote/workspace` side by side in layer 4, and a component may depend only on lower layers. The history engine builds and checks export paths while it fetches, plans stale files and rebuilds history: it calls the path builder, the segment rule and the path checks that phase 4 moves into `remote/export`. With both in layer 4, history could not use export, and the path rules would have to stay inside the engine or be copied. `remote/workspace` reads export's layout constants and has the same problem.

## Considered Options

* Keep the path rules inside `remote/history`.
* Put `remote/export` in its own layer below `remote/history` and `remote/workspace`.

## Decision Outcome

Chosen option: "Put `remote/export` in its own layer below `remote/history` and `remote/workspace`", because the export's on-disk layout is a lower concept than the engine that fills it, and one package then owns every rule about where an export file may live.

Packages sit in eight layers, plus test helpers, and a lower layer never imports a higher one:

| Layer | Packages |
| --- | --- |
| 0 | `errs`, `fsutil`, `iostreams`, `frappe/compat` |
| 1 | `run`, `result` |
| 2 | `project`, `creds`, `files/*` |
| 3 | `frappe`, `remote/site`, `remote/gitx` |
| 4 | `remote/export`, `services`, `toolchain`, `selfupdate` |
| 5 | `remote/history`, `remote/workspace` |
| 6 | `remote/pull`, `remote/push`, `env` |
| 7 | `cli/cmdutil`, `cli/*` |
| test | `_test.go` files only |

`remote/workspace` sits in layer 5 because it reads export's layout constants. The confinement gates of 0003 are unchanged: depguard and forbidigo still confine `os/exec`, the standard streams, `fmt.Print*`, `os.Exit`, file writes, cobra, YAML, TOML and `net/http` to their owning packages.

### Consequences

* Good, because history, workspace, clone and pull build and check export paths through one package, and that package is the one place that writes entity files.
* Bad, because the stack is one layer deeper, and a package that needs export's layout has to sit above layer 4.

### Confirmation

`.go-arch-lint.yml` maps `export` as a component that may depend on `errs`, `fsutil` and `site`, and lists it as a dependency of `history` and `pull`; `make arch` fails if export imports history or anything above it.
