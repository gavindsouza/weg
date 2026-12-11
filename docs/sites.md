# Sites

The app layout and the bench layout are described in [getting started](getting-started.md#pick-a-layout).

`weg site` creates, lists, changes, backs up and drops the sites of a bench. It works on a bench layout, a directory with `weg.toml`, and on an app layout, where `[tool.weg]` in the app's `pyproject.toml` holds the sites and the bench lives in `.weg/bench/`. A bench an older weg made directly in `.weg/` makes it exit 2 with code `old_layout` and the message in [the local environment](local.md), which starts ``<root>/.weg holds a bench made by an older weg, with its files directly in .weg/. ... Run `weg init` in <root> to re-initialise ...``. Every command reads and changes `weg.toml` and `.weg/state.json` the way [sync](local.md) does, and talks to Frappe through its own commands.

## Commands

```bash
weg site list                           # a table of the sites
weg site list --json                    # the same as a JSON list
weg site new shop.localhost --apps erpnext --default
weg site use shop.localhost             # make it the default site
weg site install-app shop.localhost hrms payments
weg site uninstall-app shop.localhost hrms --destroy
weg site backup                         # the default site; prints the backup directory
weg site backup shop.localhost --json   # the backup's record
weg site restore shop.localhost         # from the newest backup
weg site restore shop.localhost --from .weg/backups/shop.localhost/20260101T120000Z --overwrite
weg site restore shop.localhost --from-version-change --overwrite   # the backup a Frappe version change took
weg site drop shop.localhost --destroy
weg site browse                         # prints http://shop.localhost:8000
```

- **`list`** shows each site weg.toml lists, each one weg created and each directory under `sites/` that holds a `site_config.json`, with its default mark, its apps and a note when it is not created yet or no longer in `weg.toml`. `--json` prints one object per site (`name`, `default`, `in_config`, `in_state`, `exists`, `apps`); `--jq` filters it.
- **`new`** adds the site to `weg.toml` (comments in the file stay), starts MariaDB and Redis if they are down, creates the site and installs its apps. A step that fails leaves the site listed, so running the command again or `weg sync` resumes it. `--default` makes it the default site.
- **`use`** moves `default = true` in `weg.toml` to the site.
- **`install-app`** and **`uninstall-app`** install and remove apps of the bench on a site and keep the site's `apps` list in `weg.toml` in step. `frappe` is part of every site and cannot be removed.
- **`browse`** only prints the address, `http://<site>:<web port>`; it opens nothing.

A command that takes an optional site (`backup`, `browse`) uses the argument, then `WEG_SITE`, then the site marked `default = true`, then the only site.

Progress and notes go to stderr. stdout carries data only: the table, the JSON, the backup directory or the address; the other commands print nothing there. Errors exit 1, a mistake in the command exits 2, a refused confirmation exits 3 and Ctrl-C exits 130.

## Backups

`weg site backup` writes Frappe's database dump and the public and private file archives into `.weg/backups/<site>/<UTC time>/`, with a copy of the site's `site_config.json` beside them. They live outside `sites/<site>/private/backups`, which Frappe prunes, and `.weg/.gitignore` keeps them out of git. weg never deletes a backup; the directory grows until you remove old ones, and `weg doctor` reports its size.

`drop` and `uninstall-app` take a backup first, unless `--no-backup` says otherwise. If the backup fails, nothing is dropped or removed.

## Drop, restore and the confirmations

These commands destroy data, so each asks. On a terminal they ask a yes or no question. Off a terminal they exit 3 and name the flag that answers it:

| Command | Flag | What it destroys |
|---|---|---|
| `drop` | `--destroy` | the site's database; Frappe archives its directory |
| `uninstall-app` | `--destroy` | the app's data on that site |
| `restore` | `--overwrite` | the database and files of a site that exists |

Restoring a site that was dropped needs no confirmation: nothing is overwritten, and its `site_config.json` is put back from the backup so it gets the database name and credentials it had. List the site in `weg.toml` again, or keep it unlisted; `weg sync` never drops it either way.

## Dropping versus sync keeping

`weg sync` never drops anything. A site that `weg.toml` no longer lists stays on disk and in `.weg/state.json`, and the plan names it as kept, with the command that drops it. `weg site drop` is that command. It deletes the site's database through Frappe, then removes the site's entry from `weg.toml` and forgets the site in `.weg/state.json`, in that order, so a failure in between leaves the site listed as kept and never plans it for re-creation.

## Commands that no longer exist

| Old command | Now |
|---|---|
| `weg site config` | `weg bench set-config` |
| `weg site password` | `weg bench set-admin-password` or `weg bench set-password` |
| `weg site install` | `weg site install-app` |
| `weg site hosts` | gone; add `127.0.0.1 <site>` to `/etc/hosts` yourself |
| `weg site browse` opening a browser | `weg site browse` prints the address |
