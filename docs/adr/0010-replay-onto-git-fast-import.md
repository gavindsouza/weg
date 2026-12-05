---
status: accepted
date: 2026-12-03
decision-makers: repository owner
---

# Replay history onto git fast-import

Source: rebuild proposal, decision 9.

## Context and Problem Statement

Each replayed Version is written by four or five git processes through the real index and working tree, and an interrupted pull needs a touched-path rollback.

## Decision Outcome

Chosen option: a writer interface with a `git fast-import` implementation, built within the rebuild in phase 5. A dual-writer helper runs both writers on every scenario and the old writer is deleted only after both produce identical tip commit IDs, index and working tree, including on real v15 and v16.

### Consequences

* Good, because an interrupt leaves the export unchanged and replay gets faster.
* Bad, because phase 5 adds about two weeks and a temporary second writer.
