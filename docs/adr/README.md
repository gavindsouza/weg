# Architecture decision records

Decisions are recorded as MADR 4.0.0 files in this directory. To add one, copy `adr-template.md` to the next free number and a short imperative title (`0012-title-in-kebab-case.md`), fill in the front matter (a status and a date are required) and the sections that matter, and add it to the index below in the same commit. An accepted record is not rewritten; a later record supersedes it and both say so. The old findings and roadmap document lives in [docs/archive/](../archive/).

| Record | Status |
| --- | --- |
| [Record decisions in MADR](0001-record-decisions-in-madr.md) | accepted |
| [Rebuild in place behind a legacy list](0002-rebuild-in-place-behind-a-legacy-list.md) | accepted |
| [Seven layers and confinement gates](0003-seven-layers-and-confinement-gates.md) | accepted |
| [Compare gate files against the base branch](0004-gate-files-compared-against-the-base-branch.md) | accepted |
| [One check command with Nix-provided tools](0005-one-check-command-with-nix-provided-tools.md) | accepted |
| [Output and exit code contract](0006-output-and-exit-code-contract.md) | accepted |
| [Linux first, macOS second](0007-linux-first-macos-second.md) | accepted |
| [Frappe v15 and v16 only](0008-frappe-v15-and-v16-only.md) | accepted |
| [REST only for remote access](0009-rest-only-remote-access.md) | accepted |
| [Replay history onto git fast-import](0010-replay-onto-git-fast-import.md) | accepted |
| [Credentials in the keyring with a file fallback](0011-credentials-in-keyring-with-file-fallback.md) | accepted |
