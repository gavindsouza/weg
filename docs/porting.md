# Porting an app to v16

This guide takes a Frappe app that works on v15 and makes it work on v16, using `weg test --frappe 15,16` as the check. To move a whole bench between versions instead, see [Changing the Frappe version](version-change.md).

## What breaks

Frappe publishes the list of changes for each major version. Start with its own [migration guide for version 16](https://github.com/frappe/frappe/wiki/Migrating-to-version-16), and read it against your app's code. This page does not repeat it.

One part is certain from weg's own compatibility profile (`internal/frappe/compat/versions.toml`): the toolchain differs.

| | Frappe 15 | Frappe 16 |
|---|---|---|
| Python | 3.11 | 3.14 |
| Node | 20 | 24 |
| MariaDB | 10.6 | 10.11 |
| Redis | 6.2 | 7 |

Code that runs on Python 3.11 can fail on 3.14, and a JavaScript dependency that builds on Node 20 can fail on Node 24. The test run on each version shows which of your code is affected.

## Running both versions

```sh
weg test --frappe 15,16
weg test --frappe 15,16 --json
```

weg builds one bench per version in `.weg/test/<major>/` with your app linked from your working tree, runs the app's tests in each and keeps the benches, so a rerun only does what changed. The first run is slow; later ones are not. `--rm` removes the benches afterwards. The details are in [Testing](test.md#testing-against-15-and-16).

Reading the result:

- The test output goes to stderr, with one summary line per version.
- The exit code is 0 when every version passed, otherwise the first failed run's own status. An unsupported or repeated version exits 2, and Ctrl-C exits 130.
- With `--json`, stdout carries one object per version: `{"frappe", "bench", "exit_code", "passed"}`. A script can read `passed` for each version.
- A failure on 16 only is code that needs a change for 16. A failure on both is a bug in the app or its tests, not in the port.

Narrow a run while you fix something: `weg test --frappe 16 --module my_app.tests.test_api --failfast`.

## Checklist

- **Branches.** Decide whether the app keeps one branch for both versions or one per version (`version-15`, `version-16`). One branch needs code that works on both, which is what `weg test --frappe 15,16` checks. Separate branches need the test run on each branch.
- **`required_apps`.** weg does not add an app's required apps for you. List every app yours depends on in the project, so the test benches install them ([Known limitations](known-limitations.md)).
- **Hooks.** Check `hooks.py` for hook names and signatures that the v16 migration guide changes.
- **Deprecated APIs.** Search the app for the functions and methods the guide lists as removed or renamed. Warnings on 15 are the early signal.
- **JavaScript build.** The build runs on Node 24 for 16. Fix the dependency or build errors that show in the test run's output.
- **Patches.** Patches run during `migrate`. Check that each one still runs on 16 and is safe to run on a site that has already had it.
- **CI.** Run `weg test --frappe 15,16` in CI so both versions stay green.

## The loop

1. Run `weg test --frappe 15,16`.
2. Read the failing version's output on stderr and fix the cause.
3. Rerun, narrowing with `--module` or `--test` if the suite is slow.
4. When both versions pass, commit.

Repeat until a full run passes on both versions, then commit that state.

## Moving a bench

This guide changes an app's code. Moving a bench and its sites from Frappe 15 to 16 is a different job, covered in [Changing the Frappe version](version-change.md).
