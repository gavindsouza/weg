# Concepts

The ideas the rest of the documentation builds on: the two project layouts, the plan that `weg sync` works from, how a remote site's history becomes git history, and where shell-access commands run.

## Layouts

A weg project is one of two shapes. [Getting started](getting-started.md#pick-a-layout) has the table for choosing; this is what each looks like on disk.

### App layout

The project root is your app's own repository. The configuration lives in `[tool.weg]` in `pyproject.toml`, and the bench is hidden in `.weg/bench/`, with your app linked into `.weg/bench/apps/<module>` rather than cloned.

```text
my-app/
├── my_app/
│   ├── __init__.py
│   └── hooks.py
├── pyproject.toml          # [tool.weg] holds the configuration
└── .weg/
    ├── .gitignore          # keeps what follows out of git
    ├── bench/              # the hidden bench: apps/, sites/, env/, devbox.json
    ├── state.json          # what weg created
    ├── run/                # sockets, logs, recorded process groups
    ├── backups/            # one directory per site
    └── test/               # one bench per Frappe version for weg test --frappe
```

### Bench layout

The project root is a bench. The configuration lives in `weg.toml`, and `apps/` and `sites/` sit beside it.

```text
my-bench/
├── weg.toml
├── devbox.json
├── apps/
│   ├── frappe/
│   └── erpnext/
├── sites/
│   └── mysite.localhost/
└── .weg/
    ├── .gitignore
    ├── state.json
    ├── run/
    └── backups/
```

The tables are the same in both files: in an app layout they sit under `[tool.weg]` (`[tool.weg.frappe]`, `[tool.weg.apps.<name>]`, `[[tool.weg.sites]]`, `[tool.weg.services.web]`), in a bench layout at the top level. weg finds the project from any subdirectory, and from anywhere with `-C`:

```sh
weg -C ~/projects/my-app status
```

To move from one layout to the other, make a new project with `weg new` and move the app over. A project made by an older weg, with its bench directly in `.weg/`, is not converted; see [an old `.weg` bench](getting-started.md#an-old-weg-bench).

## The plan and sync model

Configuration says what you want; `weg sync` makes the disk match it. The loop is always the same:

1. **Read** `weg.toml`, or `[tool.weg]` in `pyproject.toml`, and what weg recorded in `.weg/state.json`.
2. **Probe** the bench: which directories, apps, packages, builds and sites exist.
3. **Plan** the steps that close the gap. Every step carries the reason it is there, and a step whose probe shows it already satisfied is left out, so a second `sync` right after a successful one plans nothing.
4. **Apply** the steps in order, recording each one in `state.json` so an interrupted run resumes where it stopped.

```toml
[frappe]
version = "15"                 # "15", "16", or a branch like "version-15"
database = "mariadb"           # mariadb, postgres, sqlite

[apps.erpnext]
url = "https://github.com/frappe/erpnext"
branch = "version-15"          # a branch, or a tag such as "v15.121.3"

[apps.myapp]
path = "../myapp"              # a local app, linked
excluded = false               # true skips it during sync

[[sites]]
name = "mysite.localhost"
default = true
apps = ["frappe", "erpnext"]
config = { mute_emails = 1 }   # site_config.json keys, set before the apps install

[services.web]
port = 8000

[services.workers]             # queue name -> instance count
short = 1
default = 2

[services.database]
version = "10.6"               # MariaDB for a new devbox environment
```

```sh
weg add frappe/erpnext --branch version-15   # add it to the configuration, then sync
weg sync --dry-run                           # print the plan, change nothing
weg sync                                     # print the plan, then apply it
weg sync --update                            # also pull each app's branch and migrate moved sites
weg status                                   # am I in sync?
```

`sync` never drops anything. A site or app that weg created and the configuration no longer lists is **kept**, and the plan names the command that removes it (`weg site drop`, `weg remove`). Changing `[frappe] version` to another major is a [version change](version-change.md), which `sync` refuses until you pass `--allow-version-change`.

[The local environment](local.md) has the plan's format, the steps, the preflight and the `.weg/` directory in full; [services](services.md) covers what runs once the bench is built.

## Remote history

weg's remote commands keep a git history of a site's customisations without any helper app on the site. [Cloning and pulling a site](remote.md) has the behaviour; the pieces are:

- **Export.** The git repository `weg remote clone` creates. It mirrors the site's DocTypes, custom fields, property setters, scripts, reports, print formats, workflows, notifications, letter heads and Flow types, one file per document.
- **Site branch.** Each export keeps a branch `weg/site/<name>` that holds only what the site said, like a remote-tracking branch. Clone and pull write to it and never to the branch you work on; a pull then merges it in. Your own commits stay on your branch.
- **Replay.** The site's Version log is the history. A pull reads every Version row in a window and turns each one into a commit by the user who made the change, at the time they made it, going through `git fast-import`. Creations and deletions, which Frappe does not log as Versions, are replayed from the document's own fields and from Deleted Document rows. The last commit of every clone and pull, `chore(sync): reconcile`, carries whatever no Version explains, so after it the export equals the site.
- **The window.** A pull replays what happened from `last_sync` in `.weg/site.toml` to a window end taken from the site's own clock, not yours, so a change made while the pull runs falls into the next window and none is dropped.
- **Scope.** `[scope] modules` in `.weg/site.toml`, set with `weg remote clone --modules=Custom,Selling`, limits what is fetched, exported and replayed. Empty means every module.
- **The 404 rule.** A 404 from the site does not by itself mean a document was deleted: Frappe also answers it for a DocType the site lacks, or a document the API user may not see. Before removing a file, pull asks whether the same user can list that DocType. Only if it can is the file deleted; otherwise it stays, with a warning saying why.
- **Sending changes back.** `weg remote push` sends the documents your branch changed since the site branch's tip, and refuses (`needs_pull`) when the site has commits your branch lacks. After a successful push it reads back what it wrote, commits that to the site branch and merges it, so `git diff weg/site/<name> HEAD` is empty for everything it touched. See [push](push.md).

```sh
weg remote login https://mysite.frappe.cloud
weg remote clone https://mysite.frappe.cloud mysite
cd mysite
weg remote pull
weg remote push --dry-run
```

Credentials are an API key and secret, kept as described in [credentials](credentials.md).

## Shell access targets

`weg doc`, `weg call`, `weg db`, `weg py`, `weg exec` and `weg bench` act on one target, chosen in this order ([shell access](shell.md) has the rest):

1. `--url`, a remote site, over its REST API with an API key. Only `doc` and `call` accept it; the other commands are local only and exit 2 if given `--url`.
2. The export you are inside, when the working directory is in a `weg remote clone`. Its site is the target.
3. The local bench found from the working directory, and its site (`--site`, then `WEG_SITE`, then the project's default site).

Data goes to stdout, notes to stderr, and a remote target prints `Using <url> (...)` on stderr so you always know where a write is going.

## Glossary

| Term | Meaning |
|---|---|
| App layout | A project whose root is one app's repository; the bench is hidden in `.weg/bench/`. |
| Bench layout | A project whose root is a bench, configured by `weg.toml`. |
| Plan | The list of steps `weg sync` works out, each with its reason. |
| Kept | A site or app weg created that the configuration no longer lists; sync leaves it and names the command that removes it. |
| Export | The git repository a remote clone creates, one file per site document. |
| Site branch | `weg/site/<name>`: the branch that holds only what the site said. |
| Replay | Rebuilding commits from the site's Version log, Deleted Document rows and document timestamps. |
| Window | The span between `last_sync` and the site's newest change that one pull replays. |
| Scope | The modules an export covers, `[scope] modules` in `.weg/site.toml`. |
| Version change | Moving a bench to another Frappe major with `weg sync --allow-version-change`; see [version change](version-change.md). |
