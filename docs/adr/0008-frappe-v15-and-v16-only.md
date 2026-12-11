---
status: accepted
date: 2026-12-03
decision-makers: repository owner
---

# Frappe v15 and v16 only

Source: rebuild proposal, decisions made.

## Context and Problem Statement

Supporting older Frappe versions multiplies the compatibility code and the real-Frappe test matrix, and the owner's benches run v15 and v16.

## Decision Outcome

Chosen option: weg v2 supports Frappe v15 and v16 only. `frappe/compat` holds one embedded versions table that resolves to a Profile, and version literals may not appear outside it; an AST test enforces that. v13 and v14 support was deleted in phase 1.

### Consequences

* Good, because one table drives every version-dependent choice.
* Bad, because a bench on v14 or older must stay on an earlier weg.
