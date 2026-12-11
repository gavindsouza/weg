---
name: port-frappe-app
description: Use when a Frappe app that works on v15 must be made to work on v16, or to check that it runs on both.
---

# Port a Frappe app from v15 to v16

The source of truth is `docs/porting.md`. Read it first; this file only gives the order of work.

## Before you start

1. Confirm the directory is a weg project (it has a `weg.toml`) and that the app's code is committed or the changes are intended.
2. Run `weg doctor`. Fix what it reports before testing.
3. List the apps the app needs in the project. weg does not add `required_apps` itself.

## Port

1. Run `weg test --frappe 15,16 --json`. The first run builds a bench for each version and takes a while.
2. Read the result per version. Each object has `frappe`, `exit_code` and `passed`. The test output is on stderr.
3. Sort the failures. A test that fails on both versions is not a porting problem. A test that fails on 16 only is code to change.
4. Apply the checklist in `docs/porting.md` to each failure: hooks, deprecated APIs, JavaScript build, patches, `required_apps`. Use Frappe's own migration guide for version 16 for the specific change.
5. Rerun. Narrow while fixing, for example `weg test --frappe 16 --module <module> --failfast`, then run `weg test --frappe 15,16` again in full.
6. Repeat until both versions pass. Commit the fixes.

## Report

State what changed and why, and the final result for each version. Say plainly what was not checked, for example a patch that has not run on a real site.

To move a bench rather than an app's code, see `docs/version-change.md`.
