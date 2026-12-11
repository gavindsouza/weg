# The local environment

The two layouts are described in [getting started](getting-started.md#pick-a-layout).

`weg sync` makes the bench on disk match `weg.toml`. This page covers what it reads, the plan it prints, what it keeps, and the `.weg/` directory. Services are on [their own page](services.md) and sites on [another](sites.md).

These commands work on both layouts. A bench layout is a directory with `weg.toml`, and the bench is that directory. An app layout is an app's own repository whose `pyproject.toml` has `[tool.weg]`: the same tables sit under `[tool.weg]`, the bench lives in `.weg/bench/`, and the app is linked into `.weg/bench/apps/<module>` rather than cloned. The module is the `[project] name` in lower case with `-` as `_`, unless an `[tool.weg.apps.<name>]` already has `path = "."`. A relative `path` is taken from the project root in both layouts. Outside any project `weg sync` exits 2 and tells you to run `weg init`.

A bench an older weg made, with its files directly in `.weg/` (`weg.toml`, `apps/`, `sites/` or `devbox.json` there, and no `.weg/bench/`), is not converted. Every local command exits 2 with code `old_layout` and this message:

> ``<root>/.weg holds a bench made by an older weg, with its files directly in .weg/. This weg keeps the bench in .weg/bench and does not convert it. Run `weg init` in <root> to re-initialise: it moves the old .weg to .weg/old/ and builds a new bench. Kept: the app's code and git history, pyproject.toml (its [tool.weg] is rewritten after you see the diff) and everything under .weg/old/. The old sites and their databases are not carried over; stop the old bench first.``

## From weg.toml to disk

```bash
weg sync --dry-run      # print the plan, change nothing
weg sync                # print the plan, then carry it out
weg sync --update       # also pull each app's branch and migrate moved sites
weg sync --json         # {"plan": ..., "applied": ...}
weg sync --jq '.plan.steps[].id'
```

`sync` reads `weg.toml` and what weg recorded in `.weg/state.json`, probes the bench, and works out the steps that bring it to what the config says: the directory layout, `devbox.json` and the service configs, the apps (cloned on their branch, or linked for a `path` app), the Python environment for the Frappe version's toolchain, each app's Python and Node packages, the asset build, and then the sites and the apps on them. `devbox.json` gets the Frappe version's packages, except that a MariaDB pin already in it that is at least the version's own stays, because MariaDB cannot start on a data directory a newer release wrote; `[services.database] version` in `weg.toml` sets the pin outright. Each step is skipped when its probe shows it satisfied, so a second `sync` right after a successful one plans nothing, prints nothing on stdout and exits 0.

## Branches and tags

An app's `branch` in `weg.toml` names a branch or a tag. A branch is cloned and checked out as that branch. A tag, such as `branch = "v15.121.0"` for a Frappe release, is cloned and checked out detached at the commit it points at, with no local branch named after it; an annotated tag counts at the commit it tags. A checkout detached at its tag is on its pin, so a second `sync` plans nothing for it and `weg doctor` reports it as checked out. A checkout on another branch or commit gets a `switch-app` step: to a branch, weg fetches it and tracks `origin/<branch>`; to a tag, weg fetches that tag and detaches at it. Do not pin a name that origin has both as a branch and as a tag: `git clone --branch` takes the branch, but `git fetch` takes the tag, so a switch to it fails. A checkout with uncommitted changes stops the switch.

## The plan

The plan is the data `sync` prints on stdout:

```
Apps to install:
  + frappe (version-15)

Sites to create:
  + site1.localhost

Steps:
  1. layout: .weg/, apps/, config/, logs/ missing; ...
  2. devbox: devbox.json is missing
  ...
  10. start-db: the site steps below need MariaDB and Redis
```

Every step carries the reason it is there. Progress while the steps run, and the notes `Dry run: nothing applied` and `Environment is up to date`, go to stderr. With `--json` the object holds the plan (`bench`, `frappe`, `steps`, `kept`, `version_change`) and `applied`, which is true only when the steps ran. After each step weg records what it created in `.weg/state.json`, so a run that stops part way resumes from there.

`sync` asks no confirmation: it never drops anything. Ctrl-C stops the running tool and exits 130.

## Kept sites and apps

A site or an app that weg created and `weg.toml` no longer lists stays on disk. The plan names it with the command that removes it:

```
Kept (sync never drops these):
  ! site2.localhost: weg site drop site2.localhost
  ! old-app: weg remove old-app
  ! hrms on site1.localhost: weg site uninstall-app site1.localhost hrms
```

Dropping is always an explicit command.

## Updating

`weg sync --update` also fetches the branch of every cloned app and, for each app that moved, updates it, reinstalls its packages, rebuilds the assets and migrates every site. It replaces `weg update`, which no longer exists. An app with uncommitted changes stops the update with a message. An app pinned to a tag is not fetched: a tag does not move, so change the tag in `weg.toml` to move the app.

## Changing the Frappe version

When `weg.toml` asks for another Frappe major than the bench was built for, `sync` prints the version change plan (headed by `Frappe version change 15 -> 16:`, with its steps in order). Without `--allow-version-change` it changes nothing and exits 3 with `needs_confirmation`; `--dry-run` prints the plan and exits 0.

With `--allow-version-change`, `sync` first runs a preflight and refuses with `preflight_failed`, exit 3, listing every check that failed, before anything moves: an app with uncommitted or untracked files, an app whose target branch (`version-16`, or the branch set in `weg.toml`) cannot be fetched, too little free disk for the backups, the new environment and the build, a target branch whose `requires-python` or `engines.node` does not admit the new Python or Node, an app whose `[tool.bench.frappe-dependencies]` does not hold at the target branches, or a site whose `bench_migrate` lock is held. A MariaDB outside the range the new Frappe supports, or a version that cannot be read, only warns. The preflight fetches each app's target branch shallow without switching to it; `--dry-run --allow-version-change` runs it and changes nothing else.

Once the preflight passes, sync backs up every site, switches the apps, rebuilds the environment, migrates each site and starts the services, recording each step so an interrupted change continues where it stopped. [Changing the Frappe version](version-change.md) has the order, the backups, resuming, and the way back to the old version.

## The .weg directory

```
.weg/
  .gitignore     /state.json, /run/, /backups/ and /test/, and /bench/ in an app layout
  bench/         the bench, in an app layout only
  state.json     what weg created: sites, apps, installs, builds
  run/           sockets, the process-compose file, recorded process groups, locks, logs
  backups/       site backups, one directory per site
  test/          the benches weg test --frappe builds, one per Frappe version
```

`state.json`, `run/`, `backups/`, `test/` and an app layout's `bench/` stay out of git through `.weg/.gitignore`; `sync` rewrites that file when it differs. `weg.toml` or `pyproject.toml` stays tracked.
