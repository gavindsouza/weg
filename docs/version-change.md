# Changing the Frappe version

There is no upgrade command. To move a bench from Frappe 15 to 16, set the version in `weg.toml` and run `weg sync --allow-version-change`. Sync backs up every site, moves the code, rebuilds the environment and lets Frappe's own `migrate` move the data. Going back is a documented path that ends with restoring those backups. The decision and its evidence are in [ADR 0014](adr/0014-change-frappe-version-through-sync.md).

```toml
[frappe]
version = "16"
```

```bash
weg sync --dry-run                         # the plan, nothing changed
weg sync --dry-run --allow-version-change  # the plan and the preflight, nothing changed
weg sync --allow-version-change            # the change
```

Without `--allow-version-change`, sync prints the plan, changes nothing and exits 3 with `needs_confirmation`. Sync cannot reverse a change, so it asks for the flag in the same way on and off a terminal. An app whose branch is set in `weg.toml` moves to that branch. Any other app moves to the new version's branch (`version-16`), so change or remove a `branch = "version-15"` line along with the version.

## What sync does, in order

The plan is printed on stdout, headed `Frappe version change 15 -> 16:`. Progress goes to stderr, one `==> step` line per step.

| # | Step | What happens |
|---|---|---|
| 1 | `stop-app-services` | web, socketio, the workers and the scheduler stop. MariaDB and Redis stay up, because backup and migrate need them. A bench that is not running gets only MariaDB and Redis started. |
| 2 | `backup:<site>` | Each site is backed up with its files (see below). |
| 3 | `switch:<app>` | Each cloned app fetches its new branch at depth 1 and switches to it. `bench switch-to-branch` is never used. |
| 4 | `python-env` | `devbox.json` gets the new toolchain and `devbox install` runs. `env/` moves aside to `env.15`, a new `env/` is made with the new Python, and every app is installed into it, editable, in `apps.txt` order. |
| 5 | `node:<app>` | `yarn install` runs with the new Node. If yarn rewrote only `yarn.lock` files, nested ones such as `islands/yarn.lock` included, they are checked out again and the paths are logged. Any other change fails the step. |
| 6 | `build` | The assets are built for the new code. |
| 7 | `check-services` | MariaDB and Redis must answer on their sockets; they are started if they do not. |
| 8 | `migrate:<site>` | Frappe's `migrate` runs per site, in its own process group, while weg holds `.weg/run/migrate-<site>.lock`. If that lock or Frappe's `sites/<site>/locks/bench_migrate.lock` is held, the step stops with "a migrate is still running". Neither lock is ever deleted, and `bench migrate-env` is never run. |
| 9 | `start` | The app services start, and each site must answer `/api/method/frappe.ping` with `pong` on the web port within 120 seconds. |

Once `start` has passed, `.weg/state.json` records the bench as Frappe 16 and keeps the change's record, which going back needs. A `weg sync` right after plans nothing.

## The preflight

With the flag, sync runs these checks before anything moves. If any check fails, it lists them all and exits 3 with `preflight_failed`:

1. Every app's `git status --porcelain` is empty, untracked files included.
2. Every app's target branch can be fetched from origin. It is fetched at depth 1 and not switched to.
3. The disk has room for the backups, the new environment, node_modules and the build, plus a margin.
4. At each target branch, `requires-python` admits the new Python and `engines.node` admits the new Node. A missing `engines` passes.
5. Every `[tool.bench.frappe-dependencies]` entry holds against that app's `__version__` at its target branch.
6. The new version resolves to a toolchain weg sets up: a Python, a Node and yarn 1.
7. No site's `bench_migrate` lock is held.

A MariaDB outside the range the new Frappe supports gets a warning and does not stop the change.

## What is backed up, and where

Step 2 writes each site's database dump, its public and private files and a copy of its `site_config.json` into `.weg/backups/<site>/<UTC time>/`. That directory is outside `sites/<site>/private/backups`, which Frappe 16 prunes, and `.weg/.gitignore` keeps it out of git. `.weg/state.json` records each backup's paths under `version_change.backups`. It also records each app's branch and commit before the change, and whether `sites/flow-server` existed.

A recorded backup is never taken again for the same change. A rerun after migrate has started therefore cannot replace the Frappe 15 backup with a Frappe 16 one. weg never deletes backups; remove old ones yourself. Going back needs the backup of the last change, so removing it makes going back impossible: sync then refuses with `no_backup`. The old environment also stays, as `env.15`.

## Resuming after an interruption

Each step is recorded in `version_change.done` once it has finished. If the change stops, whether a step fails, the machine goes down or you press Ctrl-C (exit 130), fix the cause and run the same command again:

```bash
weg sync --allow-version-change
```

The plan then lists only the steps still to run, and sync starts at the one that did not finish. A site whose migrate was killed part way is migrated again; Frappe's migrate finishes when it is run again. Backups that were already taken are kept.

If the change cannot finish, for example because a site's migrate fails every time, go back instead: set the old version in `weg.toml` and follow [Going back](#going-back). This works once the change has backed up every site, however far it got, since every site is restored from those backups.

Before that point, keep `weg.toml` on the new version. If you set it back before every site is backed up, or set a third version at any time, every `weg sync` exits 3 with `version_change_unfinished` and changes nothing: some sites may already be migrated, and the old code must not run on them. The message names the last step that finished and lists the backups. Set the version back to the new one and run the change again until it has backed up every site.

## Going back

Frappe does not migrate a database down. Going back therefore puts the old code back and restores the backups the change took. Setting the old version and running `weg sync` without a restore is refused: with `weg.toml` on the old version, `weg sync --allow-version-change` puts the code back and stops, and every `weg sync` exits 3 with `awaiting_restore` until each site is restored. It works after a completed change, and after one that stopped part way once it had backed up every site. Run these commands in order:

1. Set the version back in `weg.toml`:

   ```toml
   [frappe]
   version = "15"
   ```

2. Put the old code and environment back:

   ```bash
   weg sync --allow-version-change
   ```

   The plan is headed `Frappe version change 16 -> 15 (going back):`. Web, the workers, the scheduler, socketio and the asset watcher stop first, so no Frappe 16 process writes into the code as it moves; MariaDB and Redis stay up. For each app, `yarn.lock` changes are checked out again, and any other change to a tracked file stops the step. The app then returns to its recorded branch and commit. The untracked files Frappe 16 left (for example ERPNext's `www/banking.html`) are listed on stderr and removed with `git clean -fd`. `env/` moves aside to `env.16`, and `env.15` moves back into place, or a new `env/` is built when it is gone. Node packages are installed again with the old Node. If `sites/flow-server` was new, it is removed. Sync then stops, with MariaDB and Redis still up and no app service started, and prints one restore command per site.

   Without the flag this step exits 3. It also exits 3, naming the sites, if any site on disk has no backup from the change, which is the case for a site created after it. If this step stops part way, run it again: it records no progress until the sites await restore, so every app is switched back and the environment rebuilt again. Once the sites await restore, `weg.toml` must stay on 15; with any other version, `weg sync` exits 3 with `version_change_unfinished`.

3. Restore every site from the change's backup:

   ```bash
   weg site restore site1.localhost --from-version-change --overwrite
   ```

   This puts the saved `site_config.json` back first, which removes the keys Frappe 16's migrate added (`flow_server_secret`, `installed_apps`). It then restores the database and files. Until every site is restored, `weg sync` exits 3 with `awaiting_restore` and starts nothing.

4. Build and start:

   ```bash
   weg sync
   ```

   This needs no flag. Sync builds the assets with the old code and Node, starts the services and waits for every site to answer ping. It then clears the change's record. The bench is on Frappe 15 again, and a further `weg sync` plans nothing.

5. Check the data with a record you know from before the change:

   ```bash
   weg doc get Customer "My First Customer"
   ```

## What going back does not undo

The restore returns each site to the moment of its backup, before the change. Anything written to a site on Frappe 16 is lost: a record added or edited after the change, uploaded files and scheduler output. Back up a site with `weg site backup` before going back if you want to keep what it holds. `env.16` stays on disk until you remove it.
