# Cloning and pulling a site

`weg remote clone` turns a site's customizations into a git repository, one file per document, and `weg remote pull` brings later changes into it as commits. This page says what those commits mean, where they land, and what stops a pull. [Pushing, syncing and status](push.md) covers the other direction: what `weg remote push` sends, what stops it, and how to recover from a push that stopped partway.

Terms used here: the **export** is the repository clone creates; the **site branch** is the branch of it that holds only what the site said; **replay** is rebuilding commits from the site's Version log; the **scope** is the list of modules the export covers.

## What a commit means

Each commit holds one change to one document, as the site recorded it, and the whole document as it was after that change, never only the fields that changed. The author, the date and the message come from the site's record of who changed it and when.

- **One Version, one commit.** Every Version row in the window becomes one commit by the user who made the change, at the time they made it.
- **Create commits.** Frappe v15 and v16 write no Version when a document is inserted, so a document created inside the window gets its create commit from its own `creation` and `owner`. A site that does write an insert Version (Frappe develop) gets that one commit instead, never two.
- **Deletions.** Frappe writes no Version on delete, so a deletion is replayed from the site's Deleted Document rows: a commit by the user who deleted it, dated when, removing the document's files. A clone replays a document deleted inside the window from the data that row holds, so its earlier commits are whole documents too.
- **Renames and child rows.** A rename is a commit that moves the file. Rows added or removed in a child table are numbered in order in every commit.
- **Repeats.** A Version identical to the one before it, or one that changes nothing the export keeps, makes no commit.
- **The reconcile commit.** The last commit of every clone and pull, "chore(sync): reconcile", carries what no Version explains: values Frappe records only in formatted form (dates, currency, translated Select values), fields changed without a Version, and the new `last_sync` in `.weg/site.toml`. After it the export equals what the site says now.

Version values are read by their field's type in the site's meta. Text, Small Text and Long Text keep their newlines (Frappe records them as `<br>`); Code, JSON, HTML Editor, Markdown Editor and Text Editor values replay byte for byte; an Int recorded as digits is a number again. If the site will not serve a doctype's meta, pull warns once for it and that doctype's Versions change only `name` and `docstatus` until it does.

## The site branch

Clone and pull never write to the branch you work on directly. Each export keeps a branch named `weg/site/<name>`, where `<name>` is the last element of the directory given to clone, snake_cased. Like a remote-tracking branch, it holds only what the site said.

1. Pull replays the site's changes, and the closing reconcile commit, onto the site branch in one step. If the pull fails or is interrupted, the branch and your working tree are as they were.
2. Once the replay is complete, the site branch is merged into the branch you have checked out: a fast-forward when you have no local commits, a merge commit over your committed edits, and a stop with git's conflict state when both changed the same file. Resolve it as any merge and commit.
3. A clone checks the site branch out on a new, unborn branch, so a new export has no untracked files.

To share it with a team, send the branch to your git remote yourself (a plain git push of `weg/site/<name>`) and let teammates fetch it. weg never fetches from or sends to your git remote. A teammate's fresh copy of the repository has the branch only as a remote-tracking ref; their first pull starts from it.

Pull refuses before it contacts the site, changes nothing, and exits 3 when:

- **`uncommitted_changes`**: a file the pull would change has staged, unstaged or untracked changes. The message names the files. Commit them or put them aside, then pull again. Edits to files the pull does not touch are left alone, except that when your branch has local commits, so the pull ends in a merge commit, anything staged stops it: git does not merge over staged changes.
- **`site_branch_behind`**: a git remote's copy of the site branch holds commits the local one lacks, because a teammate pulled since. The hint is the `git fetch` that brings it up to date, or the merge when the two have diverged, after which you switch back to your working branch.
- **`site_branch_checked_out`**: `HEAD` is on the site branch itself, for example after merging a teammate's copy into it. A pull or push moves that branch without touching your files, so it refuses. Switch to the branch you work on, then pull or push again. A `HEAD` detached at the branch's commit is not refused.
- **`unknown_push_baseline`**: only while an export made before the site branch is migrated (see [Existing exports](#existing-exports)): its `.weg/last_push_commit` is not a commit, or not an ancestor of `HEAD` (after an amend, a rebase or a branch switch), so there is no known commit to start the site branch at. Create it yourself at the last commit whose files match the site (`git branch weg/site/<name> <commit>`), or remove the file if `HEAD` holds no unpushed work, then pull or push again. Push refuses the same way, before it contacts the site.

## The window

A pull replays the Versions and deletions in a window from `last_sync` in `.weg/site.toml` to a window end. The end is taken from the site, not from your clock: the creation time of the newest Version or Deleted Document row after `last_sync`, read in the site's time zone, or the site's `Date` header when there is none. It is taken before the fetch, so a change made while the pull runs falls into the next window. Windows overlap at the boundary on purpose: a Version sharing the window's end is replayed once and is not replayed again by the next pull, and none is dropped. If the site's time zone cannot be read, pull stops before replaying; the API user needs read access on System Settings.

## Scope

`[scope] modules` in `.weg/site.toml`, set by `weg remote clone --modules=Custom,Selling`, limits what is fetched and exported. An empty list is every module.

- Documents filed outside the scope are not read, exported or replayed, and their deletions are not replayed.
- **Narrowing** keeps the files of the modules you dropped as they are, and keeps those modules listed in `modules.txt`. The site is not asked about them. The first pull after the scope changed gives one warning that lists them and how to remove them; later pulls keep them without repeating it.
- **Widening** brings the new module's documents in at their current state, with create commits for documents created inside the window and none of the earlier history.
- A module the site has no Module Def for is `unknown_module`: exit 2 on clone, before anything is created, and exit 3 on pull, before anything changes. The message lists the modules the site has.

## Paths

A document is filed under its own `module` when it has one, else the module of the DocType it belongs to (a Workflow has no module field, so it always takes its DocType's). A Client Script on ToDo whose module is Custom is therefore under `custom/`, not `desk/`. A document with neither falls back to the `_` module. The Flow types have no module and live under the fixed `flow/` folder.

## What weg exports

Each row is one entity type. Its key is the folder under the module and the switch in `[sync.entities]` of `.weg/site.toml`. `<module>` is the module the document is filed under, snake_cased: its own `module` when it has one, else the module of the DocType it belongs to (a Workflow has no module field, so it always takes its DocType's), and `<name>` is the document name, snake_cased. Custom Fields and Property Setters are kept as one file per DocType, named after it. Types marked "no" are declared but not exported yet.

Script and template fields are kept in sibling files next to the document's JSON, named after the document with the suffix the table gives, and the JSON holds no copy of them. A field that is empty has no file. A Report keeps its JSON and siblings in a folder of their own, as Frappe lays out a report.

<!-- registry:begin -->
| Type | Doctype | Path | Sibling files | Minimum Frappe | Exported |
| --- | --- | --- | --- | --- | --- |
| `doctype` | DocType | `<module>/doctype/<name>/<name>.json` | - | - | yes |
| `custom_field` | Custom Field | `<module>/custom_field/<doctype>.json` | - | - | yes |
| `property_setter` | Property Setter | `<module>/property_setter/<doctype>.json` | - | - | yes |
| `client_script` | Client Script | `<module>/client_script/<name>.json` | `<name>.js` (script) | - | yes |
| `server_script` | Server Script | `<module>/server_script/<name>.json` | `<name>.py` (script) | - | yes |
| `report` | Report | `<module>/report/<name>/<name>.json` | `<name>.py` (report_script), `<name>.js` (javascript), `<name>.sql` (query) | - | yes |
| `print_format` | Print Format | `<module>/print_format/<name>.json` | `<name>.html` (html), `<name>.css` (css) | - | yes |
| `workflow` | Workflow | `<module>/workflow/<name>.json` | - | - | yes |
| `notification` | Notification | `<module>/notification/<name>.json` | - | - | yes |
| `letter_head` | Letter Head | `custom/letter_head/<name>.json` | - | - | yes |
| `flow_agent` | Flow Agent | `flow/flow_agent/<name>.json` | `<name>.instructions.jinja` (instructions) | 16.60.0 | yes |
| `flow_tool` | Flow Tool | `flow/flow_tool/<name>.json` | `<name>.py` (code) | 16.60.0 | yes |
| `flow_trigger` | Flow Trigger | `flow/flow_trigger/<name>.json` | `<name>.condition.py` (condition), `<name>.prompt.jinja` (prompt_template) | 16.60.0 | yes |
| `flow_skill` | Flow Skill | `flow/flow_skill/<name>.json` | `<name>.instructions.jinja` (instructions) | 16.60.0 | yes |
| `workspace` | Workspace | - | - | - | no |
| `web_template` | Web Template | - | - | - | no |
| `number_card` | Number Card | - | - | - | no |
| `dashboard` | Dashboard | - | - | - | no |
| `dashboard_chart` | Dashboard Chart | - | - | - | no |
<!-- registry:end -->

## Flow agents, tools, triggers and skills

Frappe's Flow doctypes (Flow Agent, Flow Tool, Flow Trigger and Flow Skill) first shipped in Frappe 16.60.0. They have no module, so they are filed under the fixed `flow/` folder, as the table shows, and their history is replayed from the site's Version log like any other type's.

- **Which records.** Only the site's own records are exported. The rows Frappe and other apps ship (marked system generated, named like `frappe/call_api`) are never exported. Skills and knowledge bases a site adds to an agent an app shipped are not exported either.
- **What is left out.** `is_system_generated`, `app`, a Trigger's `last_fired_at`, and on every child table row its `name`, `parent`, `parenttype`, `parentfield`, `owner`, `creation` and `modified`; a row keeps its link field and its order. Any field the site's meta types as Password is left out too, on every exported type, so a Password field Frappe adds later never reaches git. The record's own `name`, `owner`, `creation`, `modified` and `modified_by` are kept.
- **Sites without Flow.** Before fetching, weg asks the site once which Flow doctypes it has. On v15, and on v16 before 16.60.0, the answer is none: the Flow types are skipped without a message, and nothing about them is fetched. A Flow file an export already holds is never removed because the site does not have its doctype.
- **Scope.** The Flow types are inside `[scope] modules` when the scope is empty or names the `Flow` module.
- **Switches.** `flow_agent`, `flow_tool`, `flow_trigger` and `flow_skill` in `[sync.entities]` are on in a new clone. An export cloned before weg knew the Flow types has no such keys, which reads as off; set them to `true` to export Flow.


## When a document answers 404

A 404 does not always mean deleted: Frappe also answers it for a DocType the site does not have, and a document the API user may not see can look missing. Before treating a 404 as a deletion, pull asks once per DocType whether the same API user can list it. If it can, the 404 is a deletion: the file, or the Custom Field or Property Setter row, is removed, with a line saying so. If it cannot (HTTP 403), or the site has no such DocType, or the question could not be asked, the file stays and a warning says which of the three it was. Nothing is skipped silently.

Files with local work not yet pushed always stay, and files of entity types switched off in `[sync.entities]` are never removed.

## Exit codes and error codes

| Exit | Meaning | Codes |
| --- | --- | --- |
| 0 | Done | |
| 1 | The site or git failed | `site_unreachable` (no answer, retryable), `site_auth` (the API key was refused), `site_error` (any other error status); on push also `push_incomplete` (stopped partway, a rerun sends the rest) and `missing_modified` |
| 2 | Wrong usage | `unknown_module` on clone |
| 3 | Refused, nothing changed | `uncommitted_changes`, `site_branch_checked_out`, `site_branch_behind`, `unknown_push_baseline` (only when migrating an export made before the site branch), `unknown_module` on pull; on push also `site_changed`, `missing_link_target`, `doctype_missing`, `needs_confirmation`, `needs_pull` and `invalid_document` |
| 130 | Interrupted | |

[Exit and error codes](push.md#exit-and-error-codes) says when push and sync return each one. A `site_changed` that Frappe returns during a push, rather than in the preflight, stops the push after the documents already written.

An interrupted clone or pull, with or without replayed commits, leaves the export as it was; run it again. A clone keeps its fetched Version cache, so the rerun continues from it.

## Existing exports

- **`.weg/last_push_commit`** is retired: the site branch is the one record of what the site holds, and clone and pull no longer write the file. An export that still has it is migrated once, then the file is gone.
- **An export made before the site branch** is migrated by its first pull or push, whichever comes first. The site branch starts at `.weg/last_push_commit` when that is an ancestor of `HEAD`, so the commits after it stay local work for push to send, and the file is removed. A pull creates the branch when it lands; a push creates it before it contacts the site, so even a push with nothing to send migrates, and `--dry-run` does not. Without the file, a pull starts the branch at `HEAD` and push refuses until a pull has made it. Any other `.weg/last_push_commit` is refused with `unknown_push_baseline` and kept, since starting at `HEAD` would record unpushed local commits as the site's and push would then skip them. `remote status` reads the file but never migrates. Cloning again is the other way, and gives whole-document history.
- **An old `sync =` key** under `[modules.<name>]` in `.weg/site.toml` is no longer read and fails the load with an unknown-key error. Remove it. Deletion safety rests on the 404 rule above.
- **Script code in the JSON** of an export made before sibling files is read as it is; its next pull moves the script out into the sibling file.
- **`weg_workspace/`**, `.gitignore` and `.pre-commit-config.yaml` of an older export stay as they are; weg no longer reads or writes them.

## Output format

weg has no global `-o` flag: `weg -o json remote status` is a usage error and exits 2. Use each command's `--json` (and `--jq` where offered), as in `weg remote status --json`; see [shell access](shell.md#no-global--o-flag).
