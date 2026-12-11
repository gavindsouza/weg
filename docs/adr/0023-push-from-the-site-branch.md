---
status: accepted
date: 2026-12-07
decision-makers: repository owner
---

# Push from the site branch

Amends 0012, 0013 and 0022. Source: rebuild proposal, the remote design and phase 8.

## Context and Problem Statement

Through phase 7 the legacy push sent what changed since `.weg/last_push_commit`, a file that pull kept as a mirror of the site branch. It compared nothing with the site before writing, so a site edit made since the last pull could be overwritten. It deleted without asking off a terminal, and after a failure partway it left no record of what had reached the site. Phase 8 rebuilds push, sync, status and info on the new architecture. Push writes to a site people rely on, so the decisions that make it safe need a record. Three accepted records also need amending where phase 8 settled what they left open.

## Decision Drivers

* A refused push must leave the site as it was, and a failed one must never lose the user's edit.
* What the site holds must be something git can name: the site branch, as for pull (0022).
* Every update must carry the `modified` it was based on, so Frappe itself refuses a stale write (0012).
* The new commands must pass the strict gates with no exception, and no legacy package may be imported.

## Considered Options

* Keep the legacy push and its baseline file, adding a preflight.
* Push from the site branch: plan from it, check against the site, write, and record the result on it.

## Decision Outcome

Chosen option: push from the site branch, because the plan, the preflight and the record after the push then all start from the same commit, and a pull and a push agree on what the site holds.

1. **The plan is the tree diff from the site branch's tip to `HEAD`.** Both sides are read from git, so only committed changes are sent. Documents are assembled from their JSON and sibling files and matched by type and name, so a moved file is an update and Custom Field and Property Setter rows are planned one at a time. The comparison ignores `modified`, `modified_by` and empty code fields, so an unchanged document is not sent. A push refuses before it contacts the site when a pushed file has uncommitted changes, when the index has staged changes or a merge is in progress, when `HEAD` lacks the tip (`needs_pull`), and when a pushed file is not a valid document (`invalid_document`). Files outside `[scope]` or of a type switched off are listed as excluded and never pushed or deleted.
2. **The preflight and the guard.** Before the first write, the push reads the site's copy of every document it creates, updates or deletes. It refuses with `site_changed`, exit 3, when a `modified` differs from the site branch's, when a document it updates is gone, or when one it creates already exists. It names the documents and writes nothing. `--force` lets an edit go over such a change, sending the site's current `modified`, and never applies to a deletion. The writer refuses to build an update without `modified` (`missing_modified`), so Frappe's own check runs on every update. That check is the guard against a writer racing the preflight.
3. **Stop at the first failure.** Documents are written in push-stage order (DocTypes, then the rest, with Flow Tools and Skills before Agents and Agents before Triggers), each Flow record after the pushed records it links to, and deletions last in the reverse order. The push stops at the first document the site refuses, so no document is written before what it links to. Any refusal other than a conflict ends the push with `push_incomplete`, exit 1. The result names what was written, the failed document with the site's message, and what was not sent. A 417 with `TimestampMismatchError` is a conflict for that document: `site_changed`, exit 3, without a retry.
4. **Deletions, rows included.** Deleting a document, removing a Custom Field or Property Setter row, and removing child table rows in an update all count as deletions. They are listed on stderr and need `--allow-delete` or a yes in a terminal; the default answer is no. Off a terminal without the flag, the push refuses with `needs_confirmation`, exit 3. Declining holds back each change that deletes as a whole, so an update that also drops rows is not sent at all, and the rest of the push goes ahead. A dry run asks nothing.
5. **The record after a push.** After the writes, whatever their outcome, the push reads back every document it finished (written, skipped as already equal, or found already deleted) and commits that state to the site branch as one commit, in the form a pull writes. It then merges the branch into the user's branch, taking only those documents' files. A failed, unsent or declined document keeps the user's version, so a rerun sends only what is left. A per-DocType rows file the push finished in part records only its finished rows and is not taken whole, so a site edit to another row waits for the next pull instead of being undone by the next push; the user's copy of that file gets the finished rows as the site now holds them, so a row created there carries the name the site gave it and is not created again. The record also runs after an interrupt.
6. **The baseline file is retired, with a one-way migration.** Clone and pull no longer write `.weg/last_push_commit`, and the site branch is the one record of what the site holds. An export that still has the file is migrated by its first pull or push: the branch starts at the file's commit when that is an ancestor of `HEAD`, and the file is removed. A push migrates once its local checks pass and before it contacts the site. A dry run and status never migrate. `unknown_push_baseline` remains only for a file that cannot start the branch.
7. **Sync is composed in the CLI.** `weg remote sync` is built in `internal/cli/remote` from the pull and push engines, because engines in one layer do not import each other. It checks the export once before the pull: uncommitted changes to any export file (`uncommitted_changes`), the push's own local refusals, and a deletion nobody can confirm (`needs_confirmation`). Then it pulls and pushes, and the push runs its preflight once.
8. **Status reads the export only, and info is its alias.** `weg remote status` reads only the export and git. It never contacts the site and never reads a secret from the keyring. It reports the site, the site branch with ahead and behind counts, the documents a push would send, the dirty files and the credentials' location, as text or, through `internal/result`, as `--json` and `--jq` with fixed keys and every list present. `info` is an alias of status rather than a second command. The legacy `--remote` flag, which contacted the site and the keyring, is gone.
9. **The mount and the Factory.** The remote group is mounted by the legacy root (`cmd.Root(f)`), not by `internal/cli`. Legacy code may import strict code, but the bridge in `internal/cli` must not gain a dependency path to the push, pull and credentials packages, and the gate comparison refuses that edge. The `cmdutil.Factory` gains only standard-library fields: `Getenv`, `Now` and a `Chatter` function read when a command runs. Each command builds its credentials Manager with `creds.ForEnv(f.Getenv, …)` and finds its project itself, so the Factory depends on no remote or credentials package. The mount can move to the new root when the bridge is drained (phase 12).

### Amendments to earlier records

* **0012**, decisions 1 and 2, are implemented. Every write request sends `X-Frappe-Agent: weg`; only Frappe develop records it, and nothing depends on it. Every update sends the site branch's `modified`, or with `--force` the site's current one, and the client refuses to build an update without one. A 417 is a conflict only for `TimestampMismatchError`; any other 417 is reported with the site's message.
* **0013**, decision 7, is implemented: the push order above, and a link check of every Link in a pushed Flow record, in its own fields and its child rows, before anything is written. A target that neither the site nor the push holds, or that the push deletes, is `missing_link_target`, exit 3, naming the record, the field or row, and the target. A cycle among created records is refused the same way. A push of a Flow type to a site without its DocType is `doctype_missing`, exit 3. Decision 8 changes: a Trigger saved with another `run_as` than the one sent is reported as a warning and listed under `rewritten` in the result, not as a failure. The document is already written by then, and a failure would only make the rerun try it again.
* **0022**, item 4, is replaced by item 6 above: the mirror is retired.

### Consequences

* Good, because a refused push leaves the site as it was, which the fake site's request log shows has no write, and a stale update is refused by Frappe even when it races the preflight.
* Good, because a push that stops partway records what reached the site and keeps every unsent edit, so the rerun is the recovery.
* Good, because push, pull and status agree on one record of the site's state, and a team shares it as a branch.
* Bad, because every push that finishes a document adds a merge commit, "Merge weg/site/<name> after pushing to <site>", to the user's branch.
* Bad, because a push needs a site branch: an export without one must pull first.
* Neutral, because `-o json remote status` now prints text, and `--json` is the way to get JSON.

### Confirmation

Fake-site scenarios in `internal/remote/push/scenario_test.go` and `write_test.go` pin a deletion-only push, row deletions recorded and declined ones not, partial failure with its summary and a rerun that sends only the rest, a failed first document keeping the edit, a subdirectory export, scope never pushed or deleted outside, an interrupt, the old-export migration, the Flow order and the missing-link refusal. `TestPushNeverUpdatesWithoutModified` fails if any update request lacks `modified`. `preflight_test.go` pins the site-change refusal with no write in the request log, `--force`, the presence gate and a team's copy ahead. The CLI tests in `internal/cli/remote` pin the deletion refusal off a terminal, commit-then-sync reaching the site, and the status JSON shape and its lack of a secret. `scripts/real-frappe.sh` runs the round trip, the stale-modified refusal, the deletion refusal and the Flow checks against disposable Frappe sites.

## More Information

### Real-Frappe results, 2026-12-07

Disposable compose projects, no published ports, removed with their volumes afterwards. The image list was the same before and after the runs.

* v15, Frappe 15.130.0: `real-frappe v15 (frappe 15.130.0): PASS (82 checks)`.
* v16, Frappe 16.63.1: `real-frappe v16 (frappe 16.63.1): PASS (106 checks)`.
* On both: a committed edit of a Server Script's `.py` reached the site; a later site edit pulled back byte for byte, and `git diff weg/site/export HEAD` was empty after each. A push over a site edit made since the last pull exited 3 with `Server Script Weg Greet changed on the site (site …, site branch …)`, and the site's `modified` and `script` were the same before and after. A deletion pushed with stdin closed and no flag exited 3 with `pass --allow-delete`, and the document stayed on the site.
* On v16: an Agent linking a Tool that neither the site nor the push had exited 3 with `Flow Agent Weg Agent Two links Flow Tool weg_tool_two (tools row 1), which the site does not have and this push does not create`, and no Agent was created. With the Tool and a Trigger committed, the push exited 0 and the site's creation times were Tool, then Agent, then Trigger, about 20 ms apart. The Trigger named `dev@example.com` in `run_as` and was pushed with the Administrator key; the site kept it and no rewrite was reported.

### Not verified

* A concurrent writer racing the preflight on real Frappe. That Frappe's row lock refuses the stale update comes from source and from the stale value sent in sequence (0012), not from two writers at once.
* `run_as` pushed with a key that has Flow User but not System Manager, where Frappe rewrites it. The fake site's rewrite is pinned by `TestPushReportsRunAsRewrite`.
* Sub-agent links and cycles among Flow Agents on real Frappe. The order and the cycle refusal are pinned on the fake site only.
