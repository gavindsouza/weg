---
status: accepted
date: 2026-12-09
decision-makers: repository owner
---

# Test against several Frappe versions in kept benches

Source: rebuild proposal, phase 11.

## Context and Problem Statement

The proposal names `weg test --frappe 15,16` as the check an app's port to a new Frappe version is measured by, and the porting guide in phase 13 relies on it. It does not say where the benches for the other versions live, how they get their apps, or whether they outlive the run. A bench takes minutes to build, so rebuilding one per run makes the check slow enough that people skip it.

## Decision Outcome

1. **One bench per version under `.weg/test/<version>`.** Each is a bench layout project of its own, with its own `weg.toml`, `.weg/state.json` and services, so `project.Find` from inside it stops there and the project's own bench is never touched. `.weg/.gitignore` lists `/test/` in both layouts.
2. **What the bench holds.** frappe comes from the project's `[apps.frappe]` url, or the default, on that version's branch. The app under test is linked by its real path: the project root in the app layout, where `apps/<app>` leads in the bench layout. Every other app the project's default site installs is cloned from its url; an app on a Frappe version branch moves to that version's branch, any other branch is kept. A relative local url is made absolute from the project's bench, where git reads it. The site is `test.localhost` with `allow_tests`. The `weg.toml` comes from the scaffold template and is written only when its bytes change.
3. **Built by the reconcile.** Each bench goes through the same reconcile as `weg sync`, with its plan on stderr, then the tests run exactly as a single `weg test` runs them. The bench's MariaDB and Redis stop after its run; its web and socketio processes never start, so it cannot clash with the project's own bench.
4. **Kept for reuse; `--rm` removes them.** This departs from the proposal, which is silent: the benches stay, so a rerun only does what changed. `--rm` removes a version's bench after its run, once its services are down.
5. **Outcome.** Versions run in the order given and a failure does not stop the next unless `--failfast`. A summary line per version goes to stderr, `--json` prints `[{frappe, bench, exit_code, passed}]`, and weg exits with the first failed run's status, or 0. An unsupported or repeated version is a usage error, exit 2.

### Consequences

* Good, because a second run against the same versions takes seconds, not minutes.
* Good, because the test benches reuse the reconcile, the services and the single-run test path rather than a second implementation.
* Bad, because kept benches use disk until `--rm` or a manual delete removes them.
* Bad, because an app on the default site with only a path, no url, cannot be put in a test bench; weg refuses and names it.

### Confirmation

`acceptance/testdata/script/test_versions.txtar` runs `--frappe 15,16` against the shims in the app layout, checks the summary, the exit status, the `--json` shape, an empty plan on a rerun, `--rm` and the refusals. The `internal/cli/apptest` tests cover the branch mapping and the linking in both layouts.
