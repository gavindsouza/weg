---
status: accepted
date: 2026-12-03
decision-makers: repository owner
---

# Linux first, macOS second

Source: rebuild proposal, decision 15.

## Context and Problem Statement

The owner develops on Linux and has limited time to chase platform gaps while rebuilding.

## Decision Outcome

Chosen option: features are built and gated on Linux. CI runs `make check` on Linux as the blocking job, and a macOS job builds and tests but is not a required check. A macOS-only gap never blocks a phase. There is no Windows build.

### Consequences

* Good, because the blocking gate is fast and deterministic.
* Bad, because a macOS regression can reach main and is found afterwards.
