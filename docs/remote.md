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
| `workspace` | Workspace | - | - | - | no |
| `web_template` | Web Template | - | - | - | no |
| `number_card` | Number Card | - | - | - | no |
| `dashboard` | Dashboard | - | - | - | no |
| `dashboard_chart` | Dashboard Chart | - | - | - | no |
<!-- registry:end -->
