---
status: accepted
date: 2026-12-03
decision-makers: repository owner
---

# Rebuild in place behind a legacy list

Source: rebuild proposal, decisions made and legacy list.

## Context and Problem Statement

weg is used daily, so a rewrite in a new repository would freeze the tool or fork it. The old code still has to keep working while the new architecture grows beside it.

## Decision Outcome

Chosen option: rebuild in the same repository, phase by phase. `legacy.txt` names every legacy path and the phase that removes it. A script generates the exclusions for golangci-lint, go-arch-lint, deadcode and the version-literal test from that one file, so legacy code is exempt and everything else is strict. A bridge root in `internal/cli` mounts the legacy cobra tree unchanged, so every command, flag and `-C` keeps working. The list may only shrink; phase 12 drains it.

The rebuild completed under [0028](0028-one-root-for-the-global-contract.md): the legacy tree, the bridge and every list entry are gone, and `legacy.txt` stays as an empty mechanism.

### Consequences

* Good, because users keep a working tool at every commit and new code is strict from its first line.
* Bad, because two architectures coexist until phase 12.
