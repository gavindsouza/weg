# Architecture decision records

Decisions are recorded as MADR 4.0.0 files in this directory. To add one, copy `adr-template.md` to the next free number and a short imperative title (`0012-title-in-kebab-case.md`), fill in the front matter (a status and a date are required) and the sections that matter, and add it to the index below in the same commit. An accepted record is not rewritten; a later record supersedes it and both say so.

| Record | Status |
| --- | --- |
| [Record decisions in MADR](0001-record-decisions-in-madr.md) | accepted |
| [Rebuild in place behind a legacy list](0002-rebuild-in-place-behind-a-legacy-list.md) | accepted; completed under 0028 |
| [Seven layers and confinement gates](0003-seven-layers-and-confinement-gates.md) | superseded by 0019 |
| [Compare gate files against the base branch](0004-gate-files-compared-against-the-base-branch.md) | accepted |
| [One check command with Nix-provided tools](0005-one-check-command-with-nix-provided-tools.md) | accepted |
| [Output and exit code contract](0006-output-and-exit-code-contract.md) | accepted; amended by 0028 |
| [Linux first, macOS second](0007-linux-first-macos-second.md) | accepted |
| [Frappe v15 and v16 only](0008-frappe-v15-and-v16-only.md) | accepted |
| [REST only for remote access](0009-rest-only-remote-access.md) | accepted |
| [Replay history onto git fast-import](0010-replay-onto-git-fast-import.md) | accepted; amended by 0022 |
| [Credentials in the keyring with a file fallback](0011-credentials-in-keyring-with-file-fallback.md) | accepted |
| [Version shapes, the agent header and the push timestamp guard](0012-version-shapes-agent-header-and-push-guard.md) | accepted; amended by 0022 and 0023 |
| [Flow doctypes: four types, replayed history, sibling files and a presence gate](0013-export-flow-doctypes-with-replayed-history.md) | accepted; amended by 0022 and 0023 |
| [Changing a bench's Frappe version from v15 to v16](0014-change-frappe-version-through-sync.md) | accepted; amended at phase 10 |
| [The local helper's reply channel: fd 3, with a reply file chosen at startup](0015-helper-replies-on-fd-3-or-a-reply-file.md) | accepted |
| [Starting and stopping process-compose: unix socket, own process group, guarded fallbacks](0016-process-compose-on-a-unix-socket.md) | accepted; amended at phase 10 |
| [Detecting a usable keyring, and falling back to the 0600 file](0017-detect-a-usable-keyring.md) | accepted; amended by 0020 |
| [Release provenance: GoReleaser, one attestation over the checksums, and what `self update` checks](0018-attest-release-checksums.md) | accepted; amended by 0030 |
| [Place the export layout below the history engine](0019-place-the-export-layout-below-history.md) | accepted |
| [Credentials file keyed by host, a store override, and the keyring error codes](0020-credentials-file-and-store-override.md) | accepted; amends 0017 |
| [Edit config with a span-preserving editor](0021-edit-config-with-a-span-preserving-editor.md) | accepted |
| [Pull onto a per-site branch](0022-pull-onto-a-per-site-branch.md) | accepted; amends 0010, 0012 and 0013; amended by 0023 |
| [Push from the site branch](0023-push-from-the-site-branch.md) | accepted; amends 0012, 0013 and 0022 |
| [Shell access on the rebuilt tree](0024-shell-access-on-the-rebuilt-tree.md) | accepted |
| [Local environment on the rebuilt tree](0025-local-environment-on-the-rebuilt-tree.md) | accepted; item 8 superseded by 0027, item 5 by 0028 |
| [Test against several Frappe versions in kept benches](0026-test-against-several-frappe-versions-in-kept-benches.md) | accepted |
| [App layout and project creation](0027-app-layout-and-project-creation.md) | accepted; supersedes item 8 of 0025 |
| [One root for the global contract](0028-one-root-for-the-global-contract.md) | accepted; supersedes item 5 of 0025, amends 0006 |
| [Build the docs site with Material for MkDocs](0029-build-the-docs-site-with-material-for-mkdocs.md) | accepted |
| [Check update provenance with gh](0030-check-update-provenance-with-gh.md) | accepted; amends items 3 and 5 of 0018 |
