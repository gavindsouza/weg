# Getting started

This page takes you from nothing to a running Frappe project: what to install, how `weg new` and `weg init` make a project, and which of the two layouts to pick.

## What you need

You install `git`, `curl` and Nix. weg does the rest.

* `git` and `curl` come from your system's package manager, with the CA certificates curl needs. The Nix installer also needs `xz` to unpack its archive (`xz-utils` on Debian).
* Nix is the one tool weg never installs: its installer may ask for root and edits your shell profiles itself. When Nix is missing, weg refuses before it writes anything and prints the command ([the toolchain page](toolchain.md) quotes it).
* devbox and uv weg installs itself, pinned and checksum-verified, into its own directory under your home, after asking on a terminal or under `--yes`.

Install weg from a checkout:

```sh
git clone https://github.com/gavindsouza/weg && cd weg
go build -o ~/.local/bin/weg .
```

## Pick a layout

| | App layout (default) | Bench layout (`--bench`) |
|---|---|---|
| Use it when | you develop one app | you develop several apps, or run a bench you already have |
| The project root is | the app's own repository | a directory with `weg.toml` |
| Config lives in | `[tool.weg]` in `pyproject.toml` | `weg.toml` |
| The bench lives in | `.weg/bench/`, hidden | the root, with `apps/` and `sites/` beside it |
| Your app is | linked into the bench, not cloned | cloned or linked under `apps/` |

State, run files and backups sit under the project root's `.weg/` in both layouts, and `.weg/.gitignore` keeps them out of git. Every local command works the same in both: `sync`, `start`, `stop`, `status`, `logs`, `site`, `doc`, `call`, `db`, `py`, `exec`, `bench` and `test`. See [the local environment](local.md).

## Create a project: `weg new`

```sh
weg new my-app                         # an app: my-app/, hidden bench in .weg/bench
weg new shop --bench                   # a bench: shop/weg.toml, apps/, sites/
weg new my-app --frappe 15 --yes       # take every default, ask nothing
```

`weg new <name>` creates the directory `<name>` under the current one and writes the files from embedded templates: for an app the module with `hooks.py` and a passing test, `pyproject.toml` with `[tool.weg]`, `README.md`, `.gitignore` and a GitHub Actions workflow (leave it out with `--no-ci`); for a bench `weg.toml`, `.gitignore` and the dev site. It then does what `weg sync` does: it prints the plan on stderr and builds the bench. `--no-sync` writes the files and stops.

On a terminal `new` asks for every value no flag gives, with the default in brackets. Off a terminal, or with `--yes`, it asks nothing and takes the defaults. Prompts and progress go to stderr; stdout carries the result only under `--json`.

| Prompt | Flag | Default | Layout |
|---|---|---|---|
| Frappe version | `--frappe N` | the newest supported (15 or 16) | both |
| Site name | `--site NAME` | `<module>.localhost` | both |
| App title | `--title TEXT` | from the name | app |
| Author name | `--author NAME` | `git config user.name` | app |
| Author email | `--email ADDRESS` | `git config user.email` | app |
| License | `--license NAME` | `MIT` | app |
| Install devbox and uv | `--yes` | asked on a terminal; refused off one | both |
| Layout | `--bench` | app | |
| CI workflow | `--no-ci` | written | app |
| Build the environment | `--no-sync` | built | both |

`--json` prints one object:

```json
{"path": "/work/my-app", "layout": "app", "app": "my_app", "frappe": 16, "site": "my-app.localhost", "synced": true}
```

`app` is absent for a bench. `synced` is false under `--no-sync`. Exit codes: 0 created, 1 a step failed (the files stay), 2 a bad name, version or flag or a file `new` would write already exists, 3 a tool is missing and weg may not install it, 130 interrupted.

## Adopt a project: `weg init`

`weg init [dir]` looks at the directory and adopts what it finds, then runs the same reconcile as `sync`.

| It finds | init does |
|---|---|
| an app repository: `pyproject.toml` and a module with `hooks.py` | writes `[tool.weg]` into `pyproject.toml` and the anchored `/.weg/` lines into `.gitignore` |
| a bench: `apps/` and `sites/` | writes `weg.toml` naming its apps and sites, and adds its `.gitignore` lines |
| an old `.weg` bench | moves `.weg` to `.weg/old`, then adopts the app as above |
| a weg project already | says so and syncs it |

A `[tool.weg]` an older weg wrote is replaced only after `init` shows the diff and you agree, or with `--yes`. Force the kind with `--app` or `--bench`.

### An old `.weg` bench

An older weg kept the bench directly in `.weg/`. The rebuilt commands do not convert it silently; they exit 2 with code `old_layout` and this message, where `<root>` is the project:

> `<root>/.weg` holds a bench made by an older weg, with its files directly in .weg/. This weg keeps the bench in .weg/bench and does not convert it. Run `weg init` in `<root>` to re-initialise: it moves the old .weg to .weg/old/ and builds a new bench. Kept: the app's code and git history, pyproject.toml (its [tool.weg] is rewritten after you see the diff) and everything under .weg/old/. The old sites and their databases are not carried over; stop the old bench first.

`init` asks before it moves anything, or takes `--yes`. Nothing under `.weg/old/` is ever deleted.

### An old `state.json`

A `.weg/state.json` the previous engine wrote is not read. `init` renames it to `.weg/state.legacy.json`, then the sync records the bench afresh. Until then the local commands refuse it and name `weg init`.

### Unattended runs

| Question | Flag | Default |
|---|---|---|
| Frappe version (app, when it cannot be read from the project) | `--frappe N` | the newest supported |
| Dev site | `--site NAME` | an app's `<module>.localhost`; a bench keeps its default site |
| Which kind of directory | `--app` or `--bench` | detected |
| Move an old `.weg`, replace `[tool.weg]`, install devbox and uv | `--yes` | refused (exit 3) off a terminal; nothing changes |
| Build the environment | `--no-sync` | built |

`--json` prints:

```json
{"path": "/work/my-app", "layout": "app", "adopted": "old_layout", "frappe": 15, "synced": true,
 "moved_to": "/work/my-app/.weg/old", "legacy_state": "/work/my-app/.weg/state.legacy.json"}
```

`adopted` is `app`, `bench`, `old_layout` or `existing`. `moved_to` and `legacy_state` appear only when something moved. Exit codes: 0 adopted, 1 a step failed, 2 nothing to adopt or a bad flag, 3 a move or replace was not agreed to or a tool is missing, 130 interrupted.

## Then

```sh
cd my-app
weg start
weg status
weg test
weg stop
```

`weg start` runs MariaDB, Redis, web, socketio, the worker and the scheduler in the background. See [services](services.md), [sites](sites.md), [testing](test.md) and the [concepts](concepts.md).
