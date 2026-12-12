# weg

[![CI](https://github.com/gavindsouza/weg/actions/workflows/ci.yml/badge.svg)](https://github.com/gavindsouza/weg/actions/workflows/ci.yml)

weg is git for your Frappe site: it keeps a remote site's customisations in git with their history replayed from the site's own Version log, and sends your edits back over REST with an API key and no helper app on the site. It also builds Frappe v15 and v16 environments that you can reproduce through Nix and devbox.

```text
$ weg remote clone https://erp.example.com catalog
Frappe version: 15.50.0
Fetching version history...
Reconstructing history...
Cloned to catalog/

$ cd catalog
$ git log --stat
commit d9381dd
Author: Administrator

    feat(api): add Greet

 custom/server_script/greet.json | 13 +++++++++++++
 custom/server_script/greet.py   |  1 +

$ weg remote push --dry-run
would update Server Script Greet
$ weg remote push
updated Server Script Greet
```

Every commit names the files it changed, and a push refuses when the site changed a document you also changed. See [Cloning and pulling](docs/remote.md) and [Pushing](docs/push.md).

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/gavindsouza/weg/main/scripts/install.sh | sh
```

Or build from source with Go, or take it from the Nix flake:

```sh
go install github.com/gavindsouza/weg@latest
nix profile install github:gavindsouza/weg
```

The script verifies the release checksum, and the build attestation when `gh` is installed. [Install and verify](docs/install.md) covers what is checked, the SLSA Build Level 2 claim and `weg self update`. No v2 release is tagged yet, so until then use `go install` or the flake.

## Quick start

### A remote site's history

```sh
weg remote login https://erp.example.com       # or set WEG_API_KEY and WEG_API_SECRET
weg remote clone https://erp.example.com catalog
cd catalog
git log --stat
weg remote push --dry-run
weg remote push
```

### A local environment

```sh
weg new my_app
cd my_app
weg start
weg status
```

`weg new` needs `git`, `curl` and Nix; it installs devbox and uv itself. See [Getting started](docs/getting-started.md).

### Shell access

```sh
weg doc get User Administrator
weg call frappe.ping
weg db query 'SELECT name FROM tabUser LIMIT 5' --json
```

These run on the project's bench. Add `--url` to `doc` and `call` to reach a remote site instead. See [Shell access](docs/shell.md).

## Supported

- Frappe 15 and 16; `develop` on a best-effort basis. Test an app against both with `weg test --frappe 15,16`.
- Linux first, macOS on arm64 supported. No Windows.

## How weg compares

| | weg | bench | Pilot | frappectl | Built-in site MCP |
|---|---|---|---|---|---|
| A remote site's customisations in git, with history | yes | no | no | no | no |
| Send edits back to the site | yes | no | no | no | no |
| Frappe v15 | yes | yes | no | no | no |
| Nix-reproducible environments | yes | no | no | no | not applicable |
| MCP server | no | no | not checked | no | yes |

weg has no MCP server, no cloud commands and no docker image builds. [How weg compares](docs/comparison.md) has the full table, its sources and when to pick another tool.

## Status

weg v2.0 is a pre-release until it is tagged. Interfaces may still change. [Known limitations](docs/known-limitations.md) lists what is untested or missing.

## Documentation

- [Getting started](docs/getting-started.md) and [concepts](docs/concepts.md)
- [Remote sites](docs/remote.md), [pushing](docs/push.md), [credentials](docs/credentials.md)
- [Local environment](docs/local.md), [services](docs/services.md), [sites](docs/sites.md), [testing](docs/test.md), [toolchain](docs/toolchain.md), [changing the Frappe version](docs/version-change.md)
- [Porting an app from v15 to v16](docs/porting.md)
- [Command reference](docs/reference/commands.md), [architecture](docs/architecture.md), [decision records](docs/adr/README.md)

## Licence

See [LICENSE](LICENSE).
