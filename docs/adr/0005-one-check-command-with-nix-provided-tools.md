---
status: accepted
date: 2026-12-03
decision-makers: repository owner
---

# One check command with Nix-provided tools

Source: rebuild proposal, decision 13.

## Context and Problem Statement

People, CI and agent hooks need to run the same checks. Decision 13 chose a plain Makefile. The proposal pinned the tools in a separate tools module run through `go tool`, so that a contributor needs no extra install.

## Decision Outcome

Chosen option: `nix develop -c make check` is the one command, and the pinned flake provides every tool. This deviates from the proposal's `go tool` tools module. nixpkgs builds the tools with the repository's own Go version, which a `go tool` module would have to match by hand, and `deadcode` needs gotools 0.53 or later to run on this Go version, which the flake pins. The Makefile stays plain: a handful of phony targets, with anything longer than a few lines in `scripts/`.

### Consequences

* Good, because one pinned set of tools serves people, CI and hooks, and Renovate updates it through the flake lock.
* Bad, because contributors need Nix to run the full check.
