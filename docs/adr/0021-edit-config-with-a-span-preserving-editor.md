---
status: accepted
date: 2026-12-04
decision-makers: repository owner
---

# Edit config with a span-preserving editor

## Context and Problem Statement

`weg add`, `remove`, `site use` and `new` change `weg.toml` and the `[tool.weg]` table of an app's `pyproject.toml`, files people write and comment by hand. A decoder that re-encodes the whole file drops comments and reorders keys. Commands also have to find the project those files belong to, from any directory.

## Decision Outcome

**Parsing.**
- `go-toml/v2`'s `unstable` parser gives each expression's byte span, so an edit replaces only the lines it changes. It is marked unstable by its authors, so it is pinned and used in `internal/files/wegtoml` only.
- `BurntSushi/toml` does the typed decode and reports undecoded keys, which become unknown-key errors naming the key.

**Edits are re-validated.** After a splice, the new bytes are decoded and validated. The edit is kept only when the result equals the old config plus exactly that change; otherwise the file is left as it was.

**Inline and dotted forms are refused.** If the entry to change is written as an inline table or with dotted keys, the editor says so and asks for a hand edit. Rewriting those forms would mean reflowing the user's own layout.

**One package for two files.** `internal/files/wegtoml` reads and edits both `weg.toml` and `[tool.weg]` in `pyproject.toml`, with the same types. For `pyproject.toml`, tables are written under the `tool.weg.` prefix. Golden tests cover add app, remove app, set Frappe version, add site and remove site, and show comments and key order surviving.

**Project resolver (`internal/project`).**
- The nearest marker wins: walk up from the start directory, stop at the first directory that holds a wanted marker (`weg.toml`, `[tool.weg]` in `pyproject.toml`, or `.weg/site.toml`). A bench inside an export, or an export inside a bench, resolves to whichever is nearer.
- Paths are physical: the start directory is made absolute and its symlinks resolved first, so the walk follows real parents and `Root` is a real path.
- Two wanted markers in one directory are `ambiguous_project`; no marker is `no_project`; a `pyproject.toml` that cannot be parsed stops the walk with a config error rather than being skipped.
- Local commands ask for bench and app; remote commands ask for the export.

### Consequences

- The editor does not touch CRLF files specially: inserted lines end in LF.
- Nothing calls the editor until the local commands are rebuilt.
