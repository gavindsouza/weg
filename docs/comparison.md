# How weg compares

Frappe has several tools for different jobs, and they overlap with weg in places. This page says what each one does so you can pick. Every claim below was checked on 2026-12-03 against the source linked beside it. These tools change quickly, so check the link before you rely on a row.

| | weg | [bench](https://github.com/frappe/bench) | [Pilot](https://github.com/frappe/pilot) | [frappectl](https://github.com/frappe/frappectl) | Built-in site MCP |
|---|---|---|---|---|---|
| A remote site's customisations in git, with history | yes | no | no | no | no |
| Push edits back to the site | yes | no | no | no | no |
| Frappe v15 | yes | yes | no | no | no |
| Frappe v16 | yes | yes | yes | yes | yes |
| Nix-reproducible environments | yes | no | no | no | not applicable |
| Version change between majors | yes, resumable, with backups | by hand | not checked | not applicable | not applicable |
| Remote shell over REST | yes | no | no | yes | yes |
| MCP server | no | no | not checked | no | yes |

Sources, all checked on 2026-12-03:

- **weg**: this documentation and its [acceptance tests](https://github.com/gavindsouza/weg/tree/main/acceptance). weg has no MCP server, no cloud commands and no docker image builds.
- **bench**: [frappe/bench](https://github.com/frappe/bench), the classic CLI that builds v15 and v16 benches on the host. Its README says a new simplified bench is in the works and links it. Moving a bench between major versions there is a branch switch followed by an update, done by hand.
- **Pilot**: [frappe/pilot](https://github.com/frappe/pilot). Its README asks for Frappe v16 or later and names `bench.toml` as the source of truth for a bench. It does not use Nix.
- **frappectl**: [frappe/frappectl](https://github.com/frappe/frappectl), a REST API v2 command-line client for Frappe v16 and later, with credentials in the OS keyring and read-only profiles by default.
- **Built-in site MCP**: [frappe/frappe pull request 44431](https://github.com/frappe/frappe/pull/44431) added an MCP server to the framework, and [pull request 44449](https://github.com/frappe/frappe/pull/44449) backported it to version 16. Version 15 has no MCP server.

A cell that says "not checked" is a question this page did not verify, and is not a claim either way.

## Fixtures and developer-mode export

Frappe's own fixtures and developer-mode export write customisations into an app's code, where they go through the app's repository like any other change. They do not record who edited a document on a live site in Desk, and they have no push back to a site. weg works on the other side of that line: the site's own Version log becomes git history, and a push writes to the site. The two can be used together.

## Choosing

- To read and edit a live site's customisations in git, with the history of who changed what, use weg.
- To run v15 and v16 benches that you can reproduce from a file, and to test an app against both, use weg.
- If you are on v16 and need only a remote shell or read access over REST, frappectl does that and is the smaller tool.
- If you want an assistant to work on a site through MCP, use the server built into Frappe; weg has none.
- To build and deploy docker images or manage a cloud account, weg does not do that.
