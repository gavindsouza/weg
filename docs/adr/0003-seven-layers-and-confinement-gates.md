---
status: superseded by 0019
date: 2026-12-03
decision-makers: repository owner
---

# Seven layers and confinement gates

Source: rebuild proposal, architecture: layers, packages and gates.

[0019](0019-place-the-export-layout-below-history.md) replaces the layer list with eight layers that put `remote/export` below `remote/history`; the confinement gates below stand.

## Context and Problem Statement

The legacy code mixes process execution, terminal output, file writes and HTTP across packages, which makes it hard to test and to change safely.

## Decision Outcome

Chosen option: packages sit in seven layers (0 to 6, plus test helpers) and a lower layer never imports a higher one; go-arch-lint enforces this. depguard and forbidigo confine side effects to named packages: `os/exec` to `run`, standard streams, `fmt.Print*` and `os.Exit` to `iostreams` and `main`, file writes to `fsutil` and the file writers, cobra to `internal/cli`, YAML, TOML and `net/http` to their owners. The Factory (GitHub CLI style) hands each command its streams, runner and clients, so tests run in parallel with fakes.

### Consequences

* Good, because a violation fails the build instead of a review comment.
* Bad, because a new side effect needs an owning package before it can be used.
