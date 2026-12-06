# Cloning and pulling a site

`weg remote clone` turns a site's customizations into a git repository, one file per document, and `weg remote pull` brings later changes into it as commits.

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
