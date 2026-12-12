---
status: accepted
date: 2026-12-03
decision-makers: repository owner
---

# Output and exit code contract

Source: rebuild proposal, frozen contracts.

## Context and Problem Statement

Scripts and agents depend on weg's output and exit codes. The legacy commands do not all follow one contract: some print progress on stdout, and some have no `--json`.

## Decision Outcome

Chosen option: the intended contract is data on stdout only, chatter on stderr, `--json` and `--jq` for structured output, exit codes 0, 1, 2, 3 and 130, and one JSON error shape. The acceptance suite asserts this contract; a legacy command that does not meet it yet is listed in `acceptance/testdata/xfail.txt` with the phase that fixes it. Legacy exit codes stay until each command is rebuilt. `docs/CLI_CONVENTIONS.md` describes the legacy behaviour until phase 14 replaces it (amended by [0028](0028-one-root-for-the-global-contract.md): the finished root prints the one JSON error shape, and the conventions page describes it).

### Consequences

* Good, because the target is testable now while no existing behaviour changes under the bridge.
* Bad, because the documented and the intended codes differ until phase 14 (amended by [0028](0028-one-root-for-the-global-contract.md), which made them one).
