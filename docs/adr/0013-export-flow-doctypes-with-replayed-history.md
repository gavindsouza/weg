---
status: "accepted; amended by 0022 and 0023"
date: 2026-12-03
decision-makers: repository owner
---

# Flow doctypes: four types, replayed history, sibling files and a presence gate

Source: rebuild proposal, phase 0, where it was record 0003.

## Context and Problem Statement

The design exports Flow doctypes in the first release (decision 11). It left four questions open:

- What the Flow doctypes are called and how they are configured.
- Whether Frappe writes Versions for them, which decides between replayed history and snapshots.
- Which fields hold code, prompts or secrets.
- How v15 answers requests for them, since weg must skip them there without warnings.

Tested on 2026-12-03 on Frappe 16.62.2 (the latest v16 tag) and 15.129.0 (the latest v15 tag), frappe-only sites, with Administrator and System Manager API keys over `/api/resource`. The Desk save path was driven through `frappe.desk.form.save.savedocs`, the endpoint the form calls.

## Decision Outcome

Accepted for export and pull. The push preconditions (cross-site links, Trigger `run_as`, sub-agent order) are open and are settled in phase 8. The fourth type, Flow Skill, awaits the owner's answer to question 17 (default: ship it).

1. **Registry rows.** Four rows: `flow_agent`, `flow_tool`, `flow_trigger` and `flow_skill`, all with history mode `replay` and the generic fetch, push and delete handlers. Flow Skill is added because Flow Agent links to it; without the row, an exported agent cannot be pushed to a site that lacks its skills.
2. **Path.** None of the four has a `module` field, so the module is fixed as `Flow`: `flow/<type>/<name>.json`. The record-placement code gets a case for the Flow types, like Letter Head's fixed `Custom`.
3. **Scope.** List with `is_system_generated = 0`, `order_by=name asc` and a name cursor. App-shipped rows (names `<app>/<x>`) are never exported, pushed or deleted.
   - Known gap: skills and knowledge-base bindings a site adds to the Flow Agent that Frappe ships are site customizations on an app-shipped row. They are not exported in the first release, and the docs say so.
4. **Sibling files.** The JSON keeps no copy of these fields. An empty field gets no file; on push a missing file means an empty value.

   | Type | Field | File |
   |---|---|---|
   | Flow Tool | `code` (Script tools) | `<name>.py` |
   | Flow Trigger | `condition` | `<name>.condition.py` |
   | Flow Trigger | `prompt_template` | `<name>.prompt.jinja` |
   | Flow Agent | `instructions` | `<name>.instructions.jinja` |
   | Flow Skill | `instructions` | `<name>.instructions.jinja` |

   Frappe renders Agent instructions as a Jinja template, so the file says so. Whether Skill instructions are rendered the same way was not checked; plain text is valid Jinja, so one name covers both. A `.md` name was considered and rejected: nothing shows the field is Markdown.
5. **Never exported.**
   - Fields: any field whose live-meta fieldtype is Password (so a Password field Frappe adds later is never exported), `last_fired_at`, `is_system_generated`, `app`, standard metadata, and child-row `name`, `parent`, `parenttype`, `parentfield`, `owner`, `creation`, `modified`. Child rows keep their link field and order.
   - Types: Flow Model, Provider and Settings (they hold the `api_key` and `search_api_key` secrets); runtime data (Run, Session, Session Message, Session Attachment, Agent Memory, Knowledge Chunk); knowledge content (Knowledge Base, Source, Settings).
6. **Replay decoding**, limited to what was shown. This rule applies to every exported type, not only Flow.
   - Text, Small Text and Long Text: when the value has no newline and contains `<br>`, `<br>` becomes a newline. This also fixes existing types such as Property Setter `value`.
   - Int: numeric strings are already parsed by the current code when the current value is a number.
   - Code, Data and Check values are used as stored.
   - Every other fieldtype Frappe formats in Versions (Select, translated in the saving user's language; Date, Datetime and Time; Float, Currency and Percent; Link fields whose target shows its title) is skipped in intermediate commits and carried by the reconcile commit. A fieldtype moves to the applied list only when a real-Frappe check shows it round-trips.
7. **Push order and preconditions.** Tool and Skill first, then Agent, then Trigger; deletes in reverse. Frappe's `LinkValidationError` and `LinkExistsError` are shown as precondition failures naming the missing or still-linked record. That covers every cross-site link an exported record can carry: Agent `model` (Flow Model), `knowledge_bases` (Flow Knowledge Base, not exported), `roles` (Role), Trigger `run_as` (User) and `target_doctype` (DocType). Agents that link to sub-agents are ordered after them; this, and what Frappe does with a link cycle, is open.
8. **Trigger `run_as`.** Source shows that a key without System Manager gets `run_as` silently set to its own user, or an error when `run_as` names someone else, and that an enabled trigger needs an enabled, non-Guest `run_as` user who can read the agent and the target DocType. Push compares the `run_as` Frappe returns with the one sent and reports a rewrite as a failure naming the trigger. The docs recommend a System Manager key for Flow pushes.
9. **The `frappe/load_skill` tool row** that Frappe adds to an agent with skills is exported and pushed like any other row; it exists on every v16.60 and later site.
10. **v15 and older v16.** Before any Flow request, one DocType list call (`name in [...]`) decides which Flow rows are active; it returns 200 on both versions. Missing types are skipped with no message. A 404 on a Flow list request never triggers deletions. The compatibility profile records 16.60.0 as the minimum, for test selection only.
11. **Shape drift.** The nightly v16 job compares the four types' field lists against a fixture and fails loudly on a difference.

### Consequences

- Shipped types become 14 of 19 declared, or 13 of 18 if the owner declines Flow Skill. Then an agent's skill links are pushed as they are and fail on a site that lacks them.
- Decision 7 of the design (script code) widens from `.py` and `.js` siblings to `.py`, `.js` and `.jinja`, named `<name>.<ext>` for a record's one code field and `<name>.<role>.<ext>` when it has several.
- The decoder and the skip list are replay-engine changes for every type and land in phase 7, with a scenario built from the real Flow Agent Version below and one for Flow Trigger `agent` (a Link to Flow Agent, which shows its title).
- Moving an agent to a fresh site needs its model, knowledge bases, roles and `run_as` user to exist there first; push names whichever is missing.

## More Information

### Evidence

#### Which Flow doctypes exist (v16.62.2)

```
GET /api/resource/DocType?filters=[["module","=","Flow"]]&fields=[name,istable,issingle,track_changes]
Flow Agent, Flow Skill, Flow Tool, Flow Trigger           records, track_changes=1
Flow Model, Flow Provider, Flow Knowledge Base/Source       records, track_changes=1
Flow Settings, Flow Knowledge Settings                     singles
Flow Run, Flow Session, Flow Knowledge Chunk, Flow Agent Memory   runtime
Flow Agent Knowledge Base/Skill/Sub Agent/Tool, Flow Session Attachment/Message   child tables
```

Flow is a core module (`frappe/flow`). Agent, Skill and Trigger are named by `title`; Tool by `slug`. All four exported types allow rename.

```
Flow Tool:     code=Code(Python)
Flow Trigger:  condition=Code(Python), prompt_template=Code(Jinja)
Flow Agent:    instructions=Long Text        Flow Skill: instructions=Long Text
Flow Model:    api_key=Password              Flow Provider: api_key=Password
Flow Settings: search_api_key=Password
```

First tag with Flow: v16.60.0 (v16.56.0 has none; no v16.57 to v16.59 tags exist). Between v16.60.0 and v16.62.2 Flow Agent gained a `public` Check field.

#### App-shipped rows and REST access

```
Flow Tool:  is_system_generated=1, 25 rows (frappe/call_api, ...), site rows 0
DELETE Flow Tool/frappe%2Fcall_api -> ValidationError: Cannot delete system-generated Flow Tool
POST Flow Agent {tools:[{tool:"count_users"}]} before the tool existed -> 417 LinkValidationError "Could not find Row #1: Tool: count_users"
POST Flow Trigger {agent:"<agent>"} before the agent existed     -> 417 "Could not find Agent: <agent>"
DELETE Flow Tool/echo_text (linked from an agent) -> LinkExistsError
PUT Flow Tool, Agent, Trigger, Skill -> 200 each;  DELETE Flow Tool/count_users -> 202, Deleted Document written
```

#### Password masking

```
GET /api/resource/Flow Model/<model> -> "api_key": "*****************************"   (29 characters, the secret's length)
PUT api_key "*************************"  -> 200; stored secret unchanged
```

#### Versions

```
GET /api/resource/Version?filters=[["ref_doctype","like","Flow%"]]
Flow Tool    changed: [["description",...],["code","def main():\n    return ...","def main():\n    # v2\n    return ..."]]
Flow Agent   changed: [["max_iterations","100","20"],
                       ["instructions","You are a helpful test agent.<br>Be brief.","You are a helpful test agent.<br>Be very brief."]]
Flow Skill   changed: [["instructions","Always answer in one line.","Answer in two lines."]]
Flow Trigger changed: [["enabled",1,0]]
Flow Agent   added: [["tools",{...}]], removed: [["tools",{...}]]   (a Table MultiSelect PUT replaces every row)
```

No Version is written on insert. Frappe returns early when there is no earlier document and no `updater_reference` (frappe/model/document.py:1887), for every doctype. Code fields keep raw text; Text-family values have newlines replaced by `<br>` unless they already contain `<br`, `<div` or `<p` (frappe/utils/formatters.py:110). The current revert code, run on the real Versions, gave the agent's instructions at creation as `"You are a helpful test agent.<br>Be brief."`; the real value had a newline.

`last_fired_at` is written with `update_modified=False`, so it creates no Version and does not change `modified`.

#### v15 (15.129.0)

```
GET /api/resource/Flow Agent              -> 404 {"exc_type":"DoesNotExistError", ... "DocType Flow Agent not found"}
GET /api/resource/DocType?filters=[["module","=","Flow"]] -> 200 {"data": []}
v16 GET /api/resource/Flow Agent/Nope     -> 404 {"exc_type":"DoesNotExistError", ...}   (same shape as a missing type)
```

### Not verified

- Trigger `run_as` with a Flow User key and with a System Manager key (source only). Cheapest check: push a trigger with `run_as` set with each key. Phase 8.
- Cross-site links other than the model and tools: knowledge bases, roles, `run_as` user, custom `target_doctype`. Phase 8.
- Sub-agent links and link cycles. Cheapest check: two agents linking each other. Phase 8.
- Renames of any of the four types, including the Agent's rename hooks. Cheapest check: rename an Agent and a Tool and capture the Version and Deleted Document rows. Phase 7.
- Formatted values of Select, Date, Float, Currency, Percent and title-Link fields in Versions. Phase 7.
- The `<br>` decode is ambiguous for single-line text that itself contains a literal `<br`, `<div` or `<p`; the reconcile commit restores the true text.
- The Desk save path for a Trigger `prompt_template` edit and a Skill insert: no saved output, so the conclusion rests on REST and source.
- Versions written by Flow's own agent runs (`updater_reference` set).
- Whether the system Tools' `enabled` flag can be edited per site.
- A Flow User key in general; the develop branch; a site migrated from v15 to v16.60 or later.
- macOS: all of this is server-side REST behaviour; untested on a macOS host and not expected to differ.
