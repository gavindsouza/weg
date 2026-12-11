# Pushing, syncing and status

`weg remote push` sends the changes you committed in an export to its site, `weg remote sync` pulls and then pushes, and `weg remote status` shows where the export stands. A push writes to a site people rely on, so it checks everything it can before the first write and refuses rather than guess. This page says what is sent, what stops a push, and how to recover when one stops partway.

The terms (export, site branch, scope) are the ones [Cloning and pulling a site](remote.md) defines.

## Quickstart

```sh
weg remote clone https://erp.example.com catalog
cd catalog
git log --stat                                  # one commit per change the site recorded
$EDITOR custom/server_script/greet.py           # edit a Server Script's code
git commit -am 'greet: say hello'
weg remote push --dry-run                       # would update Server Script Greet
weg remote push                                 # updated Server Script Greet
```

`acceptance/testdata/script/remote_quickstart.txtar` runs these steps against a fake site on every check.

## What is sent

A push sends the documents `HEAD` changed since the tip of the site branch `weg/site/<name>`, which records the last state the site is known to hold. Both sides are read from git, so only committed changes are sent.

- **Committed only.** A file the push would send that has uncommitted changes refuses the push (`uncommitted_changes`). So do staged changes and a merge in progress, because a push ends by recording a merge commit.
- **`HEAD` must contain the site branch.** If the site branch has commits your branch lacks, pushing would undo the site's changes, so the push refuses (`needs_pull`). Run `weg remote pull`, or `git merge weg/site/<name>`, then push again. An export with no site branch at all is refused the same way until a pull creates it.
- **Whole documents.** Each document is reassembled from its JSON and its sibling files (`.py`, `.js`, `.jinja` and the others in the [registry table](remote.md#what-weg-exports)). Deleting a sibling file empties that field on the site. A renamed file is an update of the same document. Custom Fields and Property Setters are sent one row of their per-DocType file at a time.
- **Never sent.** The fields the site sets itself (`modified`, `modified_by`, `creation`, `owner`), keys starting with `__`, every field the export drops, and every field the site's meta types as Password, at the top level and in child table rows. A child row gets its name back from the site's row at the same place, so Frappe updates that row rather than replacing it.
- **Unchanged documents are skipped.** A document whose content is the same at both ends is not part of the push. A document the site already holds exactly as the export would hold it is skipped without a write and reported as `skipped`.
- **Outside the scope.** Files outside `[scope] modules`, or of a type switched off in `[sync.entities]`, are never pushed and never deleted. They are listed under `excluded` in the JSON result and in `weg remote status`.

`--dry-run` (`-n`) runs every check below that needs no answer from a person, prints one `would <action>` line per document, and writes nothing.

## The preflight

Before the first write, a push reads the site's copy of every document it would create, update or delete, and compares it with the site branch's copy.

- **`site_changed`, exit 3.** An update or delete whose `modified` on the site is not the site branch's, a document deleted on the site that the push would update, or a create of a document the site already has. The message names up to ten documents with both `modified` values, and nothing is written. Run `weg remote pull`, resolve any conflict, then push again.
- **`--force` (`-f`)** sends edits over such site changes: the update carries the site's current `modified` and the push warns for each one. It never applies to a deletion.
- **`doctype_missing`, exit 3.** The site has no DocType for a type the push would write, such as a Flow type on Frappe v15.

An update is never sent without the `modified` it was based on: weg refuses to build one (`missing_modified`, exit 1), because Frappe skips its own timestamp check for an update that has none. Frappe compares that value when it saves. If someone edits the document between the preflight and the write, Frappe answers HTTP 417 with `TimestampMismatchError`, and weg reports that document as a conflict (`site_changed`, exit 3) and stops. It does not retry. The documents written before it are recorded as written.

## Deletions

A push deletes on the site when a commit removed:

- a document's files;
- a Custom Field or Property Setter row from its per-DocType file;
- rows of a child table, such as a row of a Flow Agent's tools.

Each deletion is listed on stderr under `Will delete from <site>:` before anything is written. Then:

- **`--allow-delete`** deletes without asking.
- **In a terminal**, the push asks `Delete N documents or rows from <site>?`. The default is no.
- **Off a terminal, without the flag**, the push refuses with `needs_confirmation`, exit 3, and writes nothing.

Declining holds back every change that deletes, as a whole. An update that also removes child rows is not sent at all, so the site never gets half of it. The rest of the push goes ahead. Held-back changes are reported as `declined`, the site branch does not move for them, and they stay local changes that the next push asks about again. A delete of a document the site no longer has sends nothing and is recorded. A dry run asks nothing.

## Order, partial failure and recovery

Documents are written in link order: DocTypes first, then the other types. Among the Flow types, Tools and Skills go before the Agents that use them, and Agents before their Triggers, and every Flow record goes after the pushed records it links to. Deletions come last, in the reverse order.

The push stops at the first document the site refuses, so nothing is written before the documents it links to. The result on stdout says what happened to each document:

```
updated  Server Script Greet
failed   Client Script Hello: Syntax error in line 3
not sent Report Sales
```

- **Written** (`created`, `updated`, `deleted`) and **skipped**: the site holds them, and the site branch records them.
- **Failed**: the site refused it. The line carries the site's message. Your edit stays a local change.
- **Not sent**: never tried. Your edit stays a local change.

The exit code is 1 with `push_incomplete`, and the message says how many were pushed, which one failed and how many were not sent. To recover, fix what the site refused, commit, and push again. The rerun sends only the failed and the unsent documents, because the written ones are now on the site branch. If the failure was a conflict (`site_changed`), pull first. An interrupted push (exit 130) records what reached the site in the same way. A failed push never loses an edit.

## After a push

The push reads back from the site every document it wrote, skipped or found already deleted, and commits that state to the site branch as one commit, in the form a pull writes: the same paths, sibling files and dropped fields. It then merges the site branch into your branch, taking only those documents' files. A document that failed, was not sent or was declined keeps your version. After a successful push, `git diff weg/site/<name> HEAD` is empty for everything the push touched.

## Flow agents, tools, triggers and skills

- **Order.** Tools and Skills, then Agents, then Triggers; deletions in the reverse order.
- **Link checks.** Every Link in a pushed Flow record, in its own fields and in its child rows, must name a document that the site has or that the push creates. If one does not, the push refuses with `missing_link_target`, exit 3, before anything is written, and names the record, the field or row, and the missing target. A link to a document the push deletes is refused the same way, and so is a cycle of links among documents the push creates. Dynamic Links are not checked. If the API user cannot read a target, the push warns and leaves that link for the site to check when it saves.
- **Sites without Flow.** A push of a Flow record to a site that has no such DocType (v15, or v16 before 16.60.0) is refused with `doctype_missing`, exit 3. Set the type to `false` under `[sync.entities]` to push the rest.
- **Trigger `run_as`.** Frappe saves a Trigger pushed with a key that lacks System Manager with `run_as` set to the key's own user. The push compares the `run_as` the site saved with the one sent, warns when they differ, and lists the Trigger under `rewritten` in the JSON result. Push Flow records with a System Manager key.

## Teams

A team shares the site branch through its git remote (see [The site branch](remote.md#the-site-branch)). Push refuses with `site_branch_behind`, exit 3, before it contacts the site, when a remote-tracking copy of the site branch holds commits the local one lacks: a teammate pushed or pulled since. When the export has the branch only as a remote-tracking ref, the push refuses with `needs_pull` and gives the `git branch` command that creates it. weg never fetches from or sends to your git remote.

## Sync

`weg remote sync` is a pull followed by a push, with the push's rules: the same preflight, deletions and partial failure. Before either starts, it checks the export once and refuses with exit 3, changing nothing, when:

- any export file (a document's JSON or sibling file, `.weg/site.toml` or `modules.txt`) has uncommitted changes (`uncommitted_changes`);
- the push would delete and nobody can confirm it (`needs_confirmation`);
- anything else stops the push locally.

So commit, then sync: the pull merges the site's changes into your branch and the push sends your commits. Progress goes to stderr, and the result to stdout. `--dry-run` prints what the pull would change, in the format of `weg remote pull --dry-run`, and then what the push would send now, and changes nothing.

## Status and info

`weg remote status` (alias `weg remote info`) reads only the export and git. It never contacts the site and never reads a secret, so it works offline and writes nothing to stderr. It shows the site, the site branch and how far `HEAD` is ahead of it or behind it, the documents a push would send, the files with uncommitted changes, and where the credentials come from.

`--json` prints one object, and `--jq` filters it:

```json
{
  "site": {
    "url": "https://erp.example.com",
    "name": "catalog",
    "frappe_version": "15.130.0",
    "cloned_at": "2026-12-07 10:00:00",
    "last_sync": "2026-12-07 10:30:00",
    "apps": [{"name": "frappe", "version": "15.130.0"}],
    "scope": ["Custom"],
    "entity_types": [{"type": "server_script", "label": "Server Scripts", "enabled": true}]
  },
  "site_branch": {"name": "weg/site/catalog", "exists": true, "tip": "3ac4573…"},
  "ahead": 1,
  "behind": 0,
  "unpushed": [
    {"type": "server_script", "doctype": "Server Script", "name": "Greet",
     "path": "custom/server_script/greet.json", "action": "update"}
  ],
  "excluded": [],
  "dirty": [{"path": "notes.txt", "state": "untracked"}],
  "credentials": {"host": "erp.example.com", "source": "keyring", "path": "/home/me/.config/weg/credentials.toml"}
}
```

- Every list is present, as `[]` when empty.
- `unpushed` is `null` when the documents a push would send cannot be worked out, such as an export without a site branch or behind a teammate's copy. `unpushed_error` then says why. Otherwise `unpushed_error` is absent.
- `dirty[].state` is one of `untracked`, `conflicted`, `deleted`, `added` or `modified`.
- `credentials.source` is `env`, `export`, `file`, `keyring` or `none`. `path` is the file that holds the credential or records that the keyring holds it, and `problem` says why a file could not be read. The secret is never part of the output.

`weg remote push --json` prints the result as one object with the keys `site`, `site_branch`, `site_tip` (the site branch's tip after the push), `dry_run`, `planned`, `written`, `skipped`, `failed`, `unsent`, `declined`, `excluded` and `rewritten`. Each item has `type`, `doctype`, `name`, `path` and `action`, and a failed one also has `error` and `code`. `weg remote sync --json` prints `{"pull": …, "push": …}`, where `pull` is present only on a dry run.

Push, sync and status write only data to stdout. Progress, warnings and errors go to stderr. With `--json` or `--jq`, only warnings and failures reach stderr.

## Exit and error codes

| Exit | Meaning | Codes |
| --- | --- | --- |
| 0 | Done, or nothing to push | |
| 1 | The site or git failed | `push_incomplete` (stopped partway; rerun sends the rest), `site_unreachable`, `site_auth`, `site_error`, `missing_modified`, `git` |
| 3 | Refused | `site_changed` (in the preflight, or a 417 during the push), `missing_link_target`, `doctype_missing`, `needs_confirmation`, `uncommitted_changes`, `needs_pull`, `site_branch_checked_out`, `site_branch_behind`, `invalid_document`, `unknown_push_baseline` |
| 130 | Interrupted | |

Every refusal in the preflight writes nothing. A `site_changed` during the push stops it at that document, after the earlier ones were written and recorded.

## Existing exports

An export made before the site branch has a `.weg/last_push_commit` file instead. Its first push or pull migrates it once: the site branch starts at the file's commit when that commit is an ancestor of `HEAD`, so the commits after it are still sent, and the file is removed. A push migrates once its local checks pass and before it contacts the site, so even a push with nothing to send migrates. `--dry-run` and `weg remote status` do not migrate. A file that is not a commit, or not an ancestor of `HEAD`, is refused with `unknown_push_baseline` and kept. [Existing exports](remote.md#existing-exports) says how to recover.
