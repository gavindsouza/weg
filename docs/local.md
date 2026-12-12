# The local environment

`weg sync` makes the bench on disk match `weg.toml`. This page covers what it reads, the plan it prints, what it keeps, and the `.weg/` directory. Services are on [their own page](services.md) and sites on [another](sites.md).

These commands work on a bench layout, a directory with `weg.toml`. The app layout (files directly in `.weg/`) is not supported by this build: `weg sync` exits 2 and says so. Outside any project it exits 2 and tells you to run `weg init`.

## From weg.toml to disk

```bash
weg sync --dry-run      # print the plan, change nothing
weg sync                # print the plan, then carry it out
weg sync --update       # also pull each app's branch and migrate moved sites
weg sync --json         # {"plan": ..., "applied": ...}
weg sync --jq '.plan.steps[].id'
```

`sync` reads `weg.toml` and what weg recorded in `.weg/state.json`, probes the bench, and works out the steps that bring it to what the config says: the directory layout, `devbox.json` and the service configs, the apps (cloned on their branch, or linked for a `path` app), the Python environment for the Frappe version's toolchain, each app's Python and Node packages, the asset build, and then the sites and the apps on them. `devbox.json` gets the Frappe version's packages, except that a MariaDB pin already in it that is at least the version's own stays, because MariaDB cannot start on a data directory a newer release wrote; `[services.database] version` in `weg.toml` sets the pin outright. Each step is skipped when its probe shows it satisfied, so a second `sync` right after a successful one plans nothing, prints nothing on stdout and exits 0.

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

`weg sync --update` also fetches the branch of every cloned app and, for each app that moved, updates it, reinstalls its packages, rebuilds the assets and migrates every site. It replaces `weg update`, which no longer exists. An app with uncommitted changes stops the update with a message.

## Changing the Frappe version

When `weg.toml` asks for another Frappe major than the bench was built for, `sync` prints the version change plan (headed by `Frappe version change 15 -> 16:`, with its steps in order). Without `--allow-version-change` it changes nothing and exits 3 with `needs_confirmation`; `--dry-run` prints the plan and exits 0.

With `--allow-version-change`, `sync` first runs a preflight and refuses with `preflight_failed`, exit 3, listing every check that failed, before anything moves: an app with uncommitted or untracked files, an app whose target branch (`version-16`, or the branch set in `weg.toml`) cannot be fetched, too little free disk for the backups, the new environment and the build, a target branch whose `requires-python` or `engines.node` does not admit the new Python or Node, an app whose `[tool.bench.frappe-dependencies]` does not hold at the target branches, or a site whose `bench_migrate` lock is held. A MariaDB outside the range the new Frappe supports, or a version that cannot be read, only warns. The preflight fetches each app's target branch shallow without switching to it; `--dry-run --allow-version-change` runs it and changes nothing else.

Once the preflight passes, sync backs up every site, switches the apps, rebuilds the environment, migrates each site and starts the services, recording each step so an interrupted change continues where it stopped. [Changing the Frappe version](version-change.md) has the order, the backups, resuming, and the way back to the old version.

## The .weg directory

```
.weg/
  .gitignore     /state.json, /run/ and /backups/
  state.json     what weg created: sites, apps, installs, builds
  run/           sockets, the process-compose file, recorded process groups, locks, logs
  backups/       site backups, one directory per site
```

`state.json`, `run/` and `backups/` stay out of git through `.weg/.gitignore`; `sync` rewrites that file when it differs. `weg.toml` stays tracked.
