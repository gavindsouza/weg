---
status: "accepted; amended by 0022 and 0023"
date: 2026-12-03
decision-makers: repository owner
---

# Version shapes, the agent header and the push timestamp guard

Source: rebuild proposal, phase 0, where it was record 0002.

## Context and Problem Statement

weg v2 rebuilds git history from a site's Version log and Deleted Document rows, and pushes edits back over REST. The design left four points open:

1. What Version and Deleted Document rows Frappe writes for create, edit, rename and delete on v15 and v16: data shape, keys on insert and update, timestamps, owner fields.
2. Whether `X-Frappe-Agent` is recorded, ignored or rejected, and what the agent-only insert shape from frappe#48072 looks like.
3. Whether the current replay code handles those shapes, including a suspected double create commit.
4. Whether Frappe's timestamp check rejects a PUT carrying a stale `modified`, which the design relies on to catch push races.

Tested on 2026-12-03 against Server Script, Client Script and Custom Field on Frappe 15.129.0, 16.62.2 (the latest v15 and v16 releases that day) and develop (17.0.0-dev, which contains #47254 and #48072). Each site ran in UTC+5:30 on a UTC host, so naive-time handling would show. Requests used API-key auth as one System Manager user, sent straight to gunicorn.

## Decision Outcome

Accepted for Frappe v15 and v16. The develop-only parts (the agent insert shape, the `Agent:` trailer and any use of `data.agent`) are provisional until a v17 tag ships.

1. **Header.** Send `X-Frappe-Agent: weg`, exactly that value, on every write request: POST, PUT, PATCH, DELETE and method calls that write, such as rename or submit. Never on reads. No version gate. v15 and v16 ignore it; develop records it.
   - The intent is stated on purpose. On v17 and later, Desk shows every weg write as "using weg via API". That is accurate: weg made the change for the user. Frappe's own description of the field is narrower: software acting for the user. weg takes the wider reading on purpose and revisits it if a v17 release narrows the meaning.
   - No version suffix is added. The value is stored verbatim and a suffix would split `agent.name`.
2. **Push writes.** Every update sends the site branch's `modified` string unchanged. The writer refuses to build an update without `modified`, because a PUT without it skips Frappe's check and overwrites silently.
   - A 417 is a site conflict (exit 3) only when `exc_type` (v1) or `errors[0].type` (v2) is `TimestampMismatchError`. Any other 417 is a validation failure, reported from `_server_messages` or `errors[].message`, never from the traceback.
   - `--force` sends the freshly fetched `modified`.
   - The preflight stays as the early exit. That Frappe's row lock closes the race between preflight and write comes from source; the test sent the stale value in sequence, not from a concurrent writer.
3. **Version kinds**, read from the parsed `data`:
   - **update:** any of `changed`, `added`, `removed` or `row_changed` is non-empty. Frappe never stores a diff whose four lists are all empty.
   - **insert:** none of them is. This covers develop's agent shape, the short-lived develop shape `{creation, created_by, agent}` and the data-import shape `{creation, created_by, updater_reference}`. The commit is a create at `Version.creation` by `Version.owner`, with content from the replayed state.
   - **delete:** a Deleted Document row, at its `creation` by its `owner`.
   - The keys `agent`, `impersonated_by`, `audit_user`, `data_import` and `updater_reference` are never applied as fields.
4. **Dedupe.** When a document has an insert Version inside the window, replay drops the synthesized create for it and keeps the Version. This is required, not a guard: the single test case only avoided a second commit because both creates had the same author and identical content.
5. **Trailer (provisional, develop only).** When `data.agent` is present, append `Agent: <agent.name> via <agent.via>`, and `Impersonated-By: <impersonated_by>` the same way.
6. **Own writes.** On v15 and v16 a Version carries no marker of weg's pushes, so nothing in pull depends on `agent.name == "weg"`. On develop it is at most a hint.
7. **Clone start state.** A clone starts each document from its current state with all replayed changes undone, as a pull already does for documents outside the baseline. A document deleted inside the clone's window starts from its Deleted Document `data` as the end state, then has the replayed changes undone. Every replayed commit then holds a whole document.
8. **Formatted values.** Version `changed` values are formatted for every non-Code field, and Link fields whose target shows its title store the title. Undoing changes from the current state would carry such values backwards. Fields of types that were not shown to round-trip are skipped in intermediate commits and carried by the reconcile commit; the list is in [record 0013](0013-export-flow-doctypes-with-replayed-history.md), decision 6.
9. **Time.** Version and Deleted Document `creation` stay parsed as naive site time in the site's zone. The current output is correct.

### Consequences

- The design's agent-Versions bullet changes. The marker exists only on develop. The double create was not observed in a single-user develop pull, because identical content made the second create a no-op; the dedupe in decision 4 is required.
- The push bullets change from "sent only where phase 0 shows Frappe records it" to "sent on every write", and from "to be confirmed" to a tested rule with an exact error mapping.
- A new replay rule (decision 7) fixes a defect: today a clone's earlier commits hold only the changed fields, because the backward rebuild is switched off for clones. It needs fake-site scenarios for a live and a deleted document in phase 7.
- Replay needs no rename handling for Server Script, Client Script or Custom Field: Frappe refuses those renames on v15, v16 and develop. Other exported types were not checked.

## More Information

### Evidence

#### Lifecycle without the header (v15 and v16 identical)

```
Server Script: create  200   creation/modified "2026-12-03 19:42:47.736855"  (Date header 14:12:47 GMT)
Server Script: versions after create -> []
Server Script: edit 200
  data: {"added":[],"changed":[["allow_guest",0,1],["script","frappe.response['message'] = 1","frappe.response['message'] = 2"]],
         "data_import":null,"removed":[],"row_changed":[],"updater_reference":null}
Server Script: rename 417 ValidationError: Server Script not allowed to be renamed
Server Script: delete 202
  Deleted Document: restored=0, new_name=null, data = full document (owner, modified_by, modified)
```

Client Script and Custom Field behaved the same way. Unchanged fields sent in a PUT are left out of the diff. All three types refuse a rename on all three versions with 417 `ValidationError`, writing no Version.

Owner fields were observed with one user doing every write, so creator, editor and deleter could not be told apart. That a Deleted Document's `owner` is the deleter comes from source (it is set to the session user).

#### The agent header

v15 and v16: every request returned 200, no insert Version was written, and the update Version had exactly the plain shape. Neither build's source mentions the header. The v16 backport was closed unmerged:

```
#47255 (backport of #47254)  base=version-16-hotfix  merged_at=None  state=closed
frappe/auth.py on version-15, version-15-hotfix, version-16, version-16-hotfix: 0 matches for X-Frappe-Agent; develop: 2
```

Develop:

```
insert: {"agent":{"name":"weg","via":"API"}}
update: {"added":[],"agent":{"name":"weg","via":"API"},"changed":[["label","Weg CF","Weg CF Two"],["in_list_view",0,1]],...}
insert with "weg/2.0.0 (cli; linux)": {"agent":{"name":"weg/2.0.0 (cli; linux)","via":"API"}}
```

A delete with the header writes no Version, and the Deleted Document has no `agent` key. Develop source reads the header only for API-key and OAuth requests, caps the name at 140 characters and prefixes an OAuth client's name.

#### The stale `modified` guard

A document's `modified` was moved from m0 to m1 by another edit, then writes carrying m0 were sent:

```
                                     v15   v16   develop
v1 PUT /api/resource, stale          417   417   417   exc_type TimestampMismatchError, document unchanged
v1 PUT, current modified             200   200   200
v1 PUT, no modified                  200   200   200   no check: silent overwrite
v2 PATCH /api/v2/document, stale     417   417   417   errors[0].type TimestampMismatchError
v2 PUT, stale                        417   417   417
frappe.client.save, stale            417   417   417
```

A plain ValidationError also returns 417 (the rename refusal above), so only the error type identifies a conflict. Value formats:

```
exact "2026-12-03 19:42:52.294271"     200
ISO   "2026-12-03T19:48:48.087545"     200
no microseconds                        417
"+05:30" suffix, same instant          417
"Z" UTC form of the same instant       417
```

#### Current replay code against real sites

weg built from main, run against the sites with credentials in environment variables. These outputs were transcribed at the time; no log of them was kept.

Clone on v16: history starts at the first edit, and the first commit of a document with several Versions holds only the changed field:

```
fix(server-script): update weg-race   A _/server_script/weg_race.json
{ "script": "x = 2" }
```

Pull on develop, after creating one document with the header (create and edit), one without, and one with the header and no edit: five commits, one create per document. A Server Script update sent with the header was part of this pull; its Version data was not recorded. Commit dates carried the site offset (+05:30).

Code reference: `rebuildsBackwards` returns false for a clone (internal/remote/historybuild.go:685-690).

### Not verified

- Owner semantics with two users: create as user A, edit and delete as user B, then read `Version.owner`, `Deleted Document.owner`, `data.owner` and `data.modified_by`.
- Formatted values in Version diffs for Int, Float, Currency, Date, Select and Link fields. Only Check, Code and Data fields were exercised. Settled in phase 7 by a fake-site scenario and a real-Frappe check that edits such fields and replays them forward and backward.
- A concurrent writer between the preflight and the PUT. The row-lock claim is source only.
- Whether a reverse proxy in front of a v17 site passes `X-Frappe-Agent` through. Matters only from develop onward.
- The develop shape between #47254 and #48072, and the data-import insert shape: source only.
- OAuth naming of the agent and the 140-character cap: develop source only.
- History after a rename for doctypes that allow one: source shows old Versions re-pointed to the new name. Not run.
- `ignore_versioning_fields` dropping fields from diffs on develop: source only.
- A Deleted Document after a restore (`restored`, `new_name`).
- Older v15 and v16 patch releases.
- macOS: nothing here depends on the host platform; no macOS-only unknown came up.
