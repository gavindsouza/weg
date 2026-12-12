# Known limitations

What weg 0.1 does not do yet, or has not proven. Each item says what to expect.

- **MariaDB 10.11 to 10.6 downgrade after a restart on v16 is untested.** [Going back](version-change.md#going-back) from Frappe 16 to 15 restores the backups the change took. Whether that restore works when MariaDB 10.11 has restarted on v16 and the data must load into 10.6 has not been tried.
- **A deleted document's Versions are lost on sites with workers.** The history of a document deleted on such a site cannot be replayed from its Version log, so a pull has less to show for it.
- **`required_apps` are not added automatically.** An app's required apps must be listed in the project yourself.
- **The private-repo auth helper was dropped.** weg no longer configures git credentials for a private app repository; set them up with git as you would for any clone.
- **`doc rename` and `doc schema` are not built.** Use `weg call frappe.client.rename_doc ...` and `weg doc get DocType <name>` ([Shell access](shell.md)).
- **macOS is compiled but lightly tested.** The release builds a macOS arm64 binary, and the code builds for it, but the test suite and the real-Frappe runs happen on Linux.
- **`-vv` equals `-v`.** There is one debug level; `-vv` is accepted and means the same.
- **The Flow assistant's site-added skills and knowledge bases are not exported.** Frappe's built-in assistant agent can hold skills and knowledge bases that a site adds; a clone does not include them, so a push cannot change them.
- **Release provenance has one release behind it.** The release workflow has run for v0.1.0 only, so the commands in [Install and verify](install.md#verify-a-release) have been tried against that release alone. If a check fails on a release, report it as a bug.
