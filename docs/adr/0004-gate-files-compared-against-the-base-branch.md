---
status: accepted
date: 2026-12-03
decision-makers: repository owner
---

# Compare gate files against the base branch

Source: rebuild proposal, decision 6 and question 14 default.

## Context and Problem Statement

A gate that a pull request can edit protects nothing. An agent or contributor could remove a linter or add a legacy path to get green. The owner lands work by fast-forwarding main, and GitHub does not let an author approve their own pull request, so a plain required-review rule would block the owner.

## Decision Outcome

Chosen option: CI runs `scripts/gate-compare.sh` against the pull request's base branch and fails on a removed linter, a looser threshold, a path added to the legacy list or the expected-to-fail list, or a `nolint` without a reason. CODEOWNERS names the owner for every gate file. Main gets two rulesets as in question 14: one requires the CI checks, including the gate comparison, for everyone; the other requires code-owner review, with the owner on its bypass list. The owner applies them by hand; see `docs/maintainers/github-settings.md`.

### Consequences

* Good, because the owner's own pushes are still checked by CI, and other accounts need the owner's review to change a gate.
* Bad, because code-owner review never binds the owner; the gate comparison does.
