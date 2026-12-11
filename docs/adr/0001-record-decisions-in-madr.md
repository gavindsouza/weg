---
status: accepted
date: 2026-12-03
decision-makers: repository owner
---

# Record decisions in MADR

Source: rebuild proposal, tooling and docs.

## Context and Problem Statement

The only decision file in the repository was a 2026 findings and roadmap document, which is a backlog and not a decision. Later phases of the rebuild settle more questions, and each needs a place to be written down that a contributor can find.

## Decision Outcome

Chosen option: Markdown Architectural Decision Records (MADR 4.0.0), one short file per decision under `docs/adr/`, numbered from 0001, with a status and a date. A record is never rewritten once accepted; a later record supersedes it and says so. The template is `adr-template.md`.

### Consequences

* Good, because a decision has one findable, dated home.
* Bad, because every settled question costs a short file.
