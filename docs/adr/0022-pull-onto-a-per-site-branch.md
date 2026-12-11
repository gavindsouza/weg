---
status: "accepted; amended by 0023"
date: 2026-12-07
decision-makers: repository owner
---

# Pull onto a per-site branch

Amends 0010, 0012 and 0013. Source: rebuild proposal, the remote design and phase 7.

## Context and Problem Statement

Through phase 6, clone and pull replayed commits onto the branch the user works on. An interrupted pull had to be undone by hand, a pull overwrote uncommitted edits, the "reconcile" commit swept in whatever `git add -A` found, and the legacy push read `.weg/last_push_commit` as the one marker of what the site last said. Phase 7 changes what clone and pull do, so the decisions that shaped it need a record, and three accepted records need amending where phase 7 settled what they left open.

## Considered Options

* Keep replaying onto the working branch, with a rollback on failure.
* Replay onto a branch that holds only what the site said, then merge it into the working branch.

## Decision Outcome

Chosen option: a per-site branch, because it makes "what the site said" a thing git can name, diff and share, and an interrupted or refused pull cannot touch the user's branch.

1. **The site branch.** Each export keeps `weg/site/<name>`, where `<name>` is the last element of the directory given to clone, snake_cased. Clone and pull write every replayed commit onto it through one `git fast-import` stream. Only when the stream is complete is the branch moved and merged into the working branch: a fast-forward with no local work, a merge commit over committed local edits, git's conflict state when both touched a file. A clone checks the branch out on its unborn branch, so nothing is written to the working tree before the merge and a new export has no untracked files.
2. **Refusals, exit 3, before anything changes.** `uncommitted_changes` when a file the pull would change has staged, unstaged or untracked changes (edits to other files are left alone, but a pull that ends in a merge commit is refused while anything is staged, as git refuses that merge); `site_branch_behind` when a remote-tracking copy of the site branch holds commits the local one lacks, checked before the site is contacted; `unknown_push_baseline` when an export made before the site branch has a push baseline that is not a commit or not an ancestor of `HEAD`. weg never fetches from or sends to the team's git remote; a team shares the branch by sending it with plain git. `unknown_module` is exit 2 on clone and exit 3 on pull.
3. **The reconcile commit moves into the stream.** 0010 said the closing commit stays an ordinary commit. It is now the last commit of the same stream, built from the fetch (entity files, `modules.txt`, `site.toml` with the new `last_sync`, `.weg/.gitignore`), not from `git add -A`, so working-tree files that are not the site's never enter it. The HEAD mode of the writer, the rollback and the touched-path record are deleted.
4. **`.weg/last_push_commit` is a mirror.** The legacy push still reads it. After every clone and pull it is set to the site branch tip. Phase 8 moves push to the site branch and retires the file. An export made before the site branch starts the branch at that file's commit when it is an ancestor of `HEAD`, and at `HEAD` when the file is missing; any other value is refused, since starting at `HEAD` would make unpushed local commits look pushed.
5. **The window end.** The pull window ends at the creation time of the newest Version or Deleted Document row after `last_sync`, read in the site's time zone, or at the site's `Date` header when there is none, taken before the fetch. The local clock is not used. A row sharing the window's end is replayed once.
6. **The own-module path rule.** A document is filed under its own `module` when it has one, else the module of its DocType; a Workflow has no module and takes its DocType's. Fetch, deleted-document placement and the move check of a pull all read one rule from the registry.
7. **Narrowing a scope keeps files.** `[scope] modules` filters what is fetched and exported. Dropping a module from an existing export leaves its files as they are and warns once; the site is not asked about them. Widening brings documents in at their current state, with create commits for those created in the window. The `sync =` key under `[modules.<name>]` is gone; an old `site.toml` that has it fails to load and the key is removed by hand.
8. **The workspace package is deleted.** Script code lives in sibling files (0013 decision 4, now implemented for every type with code fields), so nothing expands code into `weg_workspace/` and a clone writes nothing it does not commit.
9. **Flow top-level metadata is kept.** 0013 decision 5 listed standard metadata among the fields never exported. The Flow records keep their own `name`, `owner`, `creation`, `modified` and `modified_by`: create commits need `creation` and `owner`, and the push guard of 0012 needs `modified`. Child-row metadata, `is_system_generated`, `app`, `last_fired_at` and every field the live meta types as Password stay out.

### Amendments to earlier records

* **0010** said the reconcile commit stays an ordinary commit and gave the replay a writer interface with two implementations. There is one writer and the reconcile commit is in its stream (item 3). The scenarios are named `TestReplayWriterScenarios` and `TestCloneReplayScenario`.
* **0012**, clone start state (decision 7), is implemented: a clone starts each document from its end state with the replayed changes undone, and a deleted document from its Deleted Document data, so every commit holds a whole document.
* **0013** decision 5 (item 9 above). Decision 6, the replay decoding, is replaced by the classification below, which the real-Frappe runs confirmed.

### Decoding classification

A replay reads every Version value by its field's type in the site's meta, read once per doctype with its child tables through `frappe.desk.form.load.getdoctype`. Source read: `get_diff` in Frappe's `version.py` and `format_value` in `utils/formatters.py`, at v15.129.0 and v16.62.2.

| Class | Fieldtypes | Replay |
| --- | --- | --- |
| Recorded as stored | Code, JSON, Text Editor, Markdown Editor, HTML Editor | Byte for byte |
| Newlines recorded as `<br>` | Text, Small Text, Long Text | `<br>` becomes a newline unless the value holds `<br`, `<div` or `<p` |
| Number recorded as digits | Int | A number again |
| No formatting branch | Data, Check, and a Link unless the document carries link titles | As recorded |
| Formatted | Select (translated), Date, Time, Datetime, Float, Currency, Percent, Duration, and a Link shown by title (v16.62.2 for a doctype with `show_title_field_in_link`) | Left as it was in every commit but the document's last, and carried by the reconcile commit |

JSON and HTML Editor are in the first row because `format_value` has no branch for JSON and the HTML Editor is on the blacklist. Shipped fields in that row: Report `json` and `query`, Print Format `html` and `format_data`, Letter Head `content` and `footer`, Workflow `workflow_data`, Custom Field `link_filters`. When the site will not serve a doctype's meta, pull warns once for it and its Versions change only `name` and `docstatus`.

### Consequences

* Good, because an interrupted, failed or refused pull leaves the working branch, index and tree as they were, and a team can share what the site said.
* Good, because every clone and pull commit holds a whole document, and a Long Text edit replays with its newlines.
* Bad, because every export has a second branch, and a pull over a conflicting edit stops in git's conflict state.
* Bad, because `.weg/last_push_commit` is a second marker until phase 8.
* Bad, because an `sync =` key must be removed by hand from an older `site.toml`, and a script still inside an older export's JSON moves out only at its next pull.
* Neutral, because the pinned replay tips moved where a behaviour changed the replayed commits, each in a commit whose body says which behaviour moved them.

### Confirmation

Fake-site scenarios pin each behaviour (`site_branch_test.go`, `site_branch_team_test.go`, `window_test.go`, `version_kinds_test.go`, `wholedoc_test.go`, `decoding_test.go`, `rule404_test.go`, `scope_test.go`, `paging_test.go`, `sibling_test.go`, `flow_test.go`, `scenario_interrupt_test.go`). A test compares the registry with the table in `docs/remote.md`. `scripts/real-frappe.sh` runs the same behaviours against disposable Frappe sites.

## More Information

### Real-Frappe results, 2026-12-07

Disposable compose projects, no published ports, removed with their volumes afterwards; the image list was the same before and after each run.

* v16, Frappe 16.63.1: `real-frappe v16: PASS (79 checks)`. The four Flow types export under `flow/` with a create and an edit commit each, with their sibling `.py` and `.jinja` files, no app-shipped rows and no `api_key` outside `.weg/site.toml`. The live field lists of the four doctypes and their child tables equal `internal/remote/site/testdata/flow_fields.json`. Text, Code (JSON) and HTML Editor edits replay their newlines byte for byte.
* v15, Frappe 15.130.0: `real-frappe v15: PASS (63 checks)`. There is no `flow/` folder and no stderr line mentions Flow, so the presence gate of 0013 decision 10 holds.
* A pull over an uncommitted edit exits 3 and leaves `HEAD`, the site branch, the index and the status as they were. `--modules Nope` exits 2.
