---
status: accepted
date: 2026-12-08
decision-makers: repository owner
---

# Changing a bench's Frappe version from v15 to v16

Source: rebuild proposal, phase 0, where it was record 0004.

## Context and Problem Statement

The design had a `weg upgrade --to 16` command with its own saved steps, `--rollback` and `--finish`. Phase 0 ran the move by hand to find a step order that works, which steps resume, what a preflight must refuse, and what going back needs. The design also assumed v16 might use pnpm, and that apps declare supported Frappe versions under `[tool.bench.frappe-dependencies]`.

After phase 0 the owner decided that weg has no upgrade command. Migrating a site's data and schema between versions is Frappe's own job (`migrate` and its patches), and weg adds no logic there. What weg owns is the order in which its reconcile engine does work it already has to do for other reasons.

Tested on 2026-12-03 on Linux, bench layout, in containers: Frappe 15.129.0 and ERPNext 15.128.0 moved to 16.62.2 and 16.62.0, twice, and taken back twice. Toolchains came from the bench image's pyenv (3.12.16, 3.14.10) and nvm (22.23.5, 24.23.0), with yarn 1.22.22, uv 0.13.12, MariaDB 11.8 and Redis 7. Redis and MariaDB ran as separate services that were never stopped. The seed was a Custom Field, a Customer, an Item, an API Server Script and a submitted Sales Invoice with its GL entries.

### What was established

- **v16 toolchain:** Python 3.14 (Frappe requires `>=3.14,<3.15`), Node 24 (`engines >=24`) and **yarn 1, not pnpm**: both version-16 branches ship a `yarn lockfile v1` and no `pnpm-lock.yaml`.
- **Branch switch:** a targeted shallow fetch per app works. `bench switch-to-branch` unshallowed Frappe to 1.1 GB with every upstream branch, took 94 s, then refused without `--upgrade`.
- **Order:** an app's code must be switched before the new Python environment is built, because editable installs read the v16 tree.
- **Lockfile churn:** ERPNext v16's `postinstall` runs a nested `yarn install` that rewrites `islands/yarn.lock`. `--frozen-lockfile` at the top level does not reach it.
- **Migrate resume:** shown once cleanly. Killed during model sync, a plain rerun finished it. A second kill during patches also finished, but that rerun overlapped a concurrent migrate, so it is not clean evidence.
- **Going back:** a restore of the pre-change backup with the v15 code and environment returned the seeded records. v16 leaves untracked build output that `git clean -fd` removes, including `erpnext/www/banking.html`, which serves a live `/banking` page on v15. 36 of 41 asset entries were missing until assets were rebuilt with the v15 Node. v16 migrate adds `flow_server_secret` and `installed_apps` to `site_config.json` and creates `sites/flow-server`.
- **frappe-dependencies** is enforced only by `bench validate-dependencies`. `bench get-app` warns, and no Frappe code reading the table was found.
- **Hazards in bench commands:** `bench migrate-env` runs `redis-cli FLUSHALL` on localhost and deletes `env` unless `--backup` is passed (source).
- **Migrate needs Redis:** Frappe's migrate checks that redis_cache is running and exits if it is down (source). The test never stopped Redis, so an order of "stop every service, then migrate" would fail on a bench where weg owns Redis.
- **Backups are not safe where bench writes them:** Frappe v16's hourly maintenance prunes `sites/<site>/private/backups` to the System Settings backup limit (source), and a restored site has its scheduler enabled.

## Decision Outcome

There is no `weg upgrade` command, and a version change is a config edit plus `weg sync`. The order of sync's steps was accepted at the start of phase 10 (bench layout), on 2026-12-08, with the amendments below. Where an amendment and the text it names differ, the amendment holds.

**No upgrade command (owner's decision).** The user edits the Frappe version in `weg.toml` or `[tool.weg]` from 15 to 16 and runs `weg sync`. Sync prints the plan like any other sync. A version change needs terminal confirmation or `--allow-version-change`, because sync cannot reverse it. Porting an app's own code to a new Frappe version is outside weg's code: a documented workflow and a repo-provided skill, with `weg test --frappe 15,16` as the check.

**Preflight, exit 3 before anything is touched:**

1. Every app's `git status --porcelain` is empty: untracked files included, ignored files excluded.
2. Every app has a branch for the target version (`version-16`, or a branch set in config), fetched shallow and not switched. In the app layout the user's own app is not switched; it must already be on a branch that passes these checks.
3. Enough free disk for the backups, the new environment (about 1.4 GB, measured with `--link-mode=copy`), node_modules (about 0.45 GB) and assets (about 0.2 GB), plus a margin that is not derived from any measurement.
4. At each target branch, read with `git show`: `requires-python` admits 3.14; `engines.node` admits 24, and a missing `engines` passes (ERPNext v16 has none).
5. Every key of `[tool.bench.frappe-dependencies]` is checked against that dependency's `__version__` at its target branch, with bench's semver-spec rules. A mismatch refuses. An app with no table is skipped without a warning (Frappe has none). A version that does not parse, such as a develop build, warns. Nothing else on weg's path enforces the table.
6. The v16 profile resolves Python 3.14, Node 24 and yarn 1.
7. No site's `bench_migrate` lock is held (non-blocking flock probe). MariaDB outside 10.6 to 11.8 warns.

**Order of sync's steps when the Frappe version changes.** Each is one of the engine's normal idempotent steps, saved singly, so a rerun after an interruption continues.

| # | Step |
|---|---|
| 1 | Stop the bench's app services: web, workers, scheduler, socketio. MariaDB, redis-cache and redis-queue stay up, because backup, migrate and restore need them. |
| 2 | Back up every site with files into `.weg/backups/<site>/`, outside the site's pruned backup folder, with a copy of `site_config.json`. State records the paths and each app's pre-change branch and commit. Never redone once recorded, so a rerun after migrate cannot replace the v15 backup with a v16 one. |
| 3 | Switch each app: add the target branch to the fetch refspec, fetch it at depth 1, switch to it tracking the remote branch. Never `bench switch-to-branch`. |
| 4 | Rebuild the Python environment for the new profile (Python 3.14, `--seed --link-mode=copy`) and editable-install each app in `apps.txt` order. |
| 5 | With Node 24, `yarn install` per app. Lockfile-only changes are checked out again and logged; any other change fails the step. |
| 6 | Build assets. |
| 7 | Check that the services migrate needs (MariaDB, Redis) are up. |
| 8 | Run Frappe's `migrate` per site, one saved step per site, in its own process group, under weg's own per-site lock. A held bench lock reports "a migrate is still running" and stops; the lock file is never deleted. Never `bench migrate-env`. |
| 9 | Start the app services. Each site's `/api/method/ping` must return pong (`/app` returns 301 on v16). |

**Going back is documented, not automated.** Frappe does not migrate a database down. Setting the version back without restoring is refused. The docs page gives the order that was run:

1. Set the version back to 15 in config.
2. Switch each app back to its recorded commit and `git clean -fd` (listing the paths first), rebuild the v15 environment and node_modules, and remove `sites/flow-server` if it was not there before.
3. Per site: copy the saved `site_config.json` back, then restore the database and files from `.weg/backups/<site>/` with `weg site restore`.
4. Rebuild assets with the v15 Node, start the services and check ping.

How sync and `weg site restore` divide steps 2 to 4, and how sync recognises that a site has been restored, was left to phase 10; amendment 3 adopts the default.

### Amendments at phase 10 (2026-12-08)

The order and the preflight above were checked against the tree as phase 9 left it (`internal/files/state`, `internal/frappe/compat`, the output contract of [0006](0006-output-and-exit-code-contract.md)) and against the process-compose re-check in [0016](0016-process-compose-on-a-unix-socket.md). These amendments are part of the accepted decision.

1. **Confirmation is the flag (replaces "terminal confirmation or `--allow-version-change`").** Sync prints the plan on stdout first. Without `--allow-version-change`, sync exits 3 with the code `needs_confirmation`, names the flag, and changes nothing: no service is stopped, no file is written and no branch is fetched, so the preflight runs only once the flag is given. `--dry-run` prints the plan and stops. A terminal prompt is not offered: the change takes minutes and sync cannot reverse it, so it is asked for the same way on and off a terminal.
2. **State shape.** `.weg/state.json` holds the change under `version_change`, written through `internal/files/state` under its lock:
   - `from`, `to`: the two Frappe majors.
   - `done`: step ids in the order they finished: `stop-app-services`, `backup:<site>`, `switch:<app>`, `python-env`, `node:<app>`, `build`, `check-services`, `migrate:<site>`, `start`. A step in `done` is not run again for this change.
   - `backups`: per site, `{dir, database, public_files, private_files, site_config}`. This replaces the single path per site that the file holds today.
   - `apps`: per app, the pre-change `{branch, commit}`.
   - `flow_server_existed`: whether `sites/flow-server` was there before the change.
   - `awaiting_restore`: the sites that going back has left for `weg site restore`.
   - `completed`: set when `start` and the ping checks have passed. A completed record stays, because going back needs its backups and commits; the next version change replaces it.
3. **Going back adopts the default division.**
   - Setting the version back and running `weg sync --allow-version-change` switches each app to its recorded commit (lockfile-only changes are checked out again first, as in step 5; any other change refuses), lists the untracked paths and then runs `git clean -fd`, rebuilds the old Python environment and node_modules, and removes `sites/flow-server` when it was new. It marks every site awaiting restore and stops before starting services. MariaDB and Redis stay up.
   - `weg site restore <site> --from-version-change --overwrite` puts back the saved `site_config.json`, then restores the database and files from the recorded backup, and takes the site off `awaiting_restore`.
   - The next `weg sync` builds assets, starts the services, checks ping and clears the record.
   - "Refused" means exit 3 without the flag; exit 3 when any site has no recorded backup; and the app services and migrate never run while a site is awaiting restore.
   - Going back's code steps (switch to a recorded commit, clean, rebuild) are idempotent, so an interrupted run is simply run again; `awaiting_restore` is the only progress it records.
4. **Locks.** weg's per-site lock is `.weg/run/migrate-<site>.lock`, held across a site's migrate step. Frappe's own lock, `sites/<site>/locks/bench_migrate.lock`, is probed non-blocking before each migrate step and is never deleted; a held lock stops the step with "a migrate is still running".
5. **Backups and ignores.** Backups go in `.weg/backups/<site>/<UTC stamp>/`, so a second change never overwrites the first one's files. Sync writes `.weg/.gitignore` with `/state.json`, `/run/`, `/backups/`. Every lock weg takes lives under `.weg/run/`, so no lock file sits in a tracked path; `internal/files/state` moves its lock from `.weg/state.lock` to `.weg/run/state.lock` for the same reason.
6. **Open items move to the phase 10 real-Frappe run.** A concurrent migrate while the first provably holds bench's lock (the phase 0 notes also record rc=1, "Failed to aquire lock", when `flock` held the lock file, against the logged concurrent run that returned 0), switching back from a tree left dirty by `yarn install`, and Python 3.14 and Node 24 resolved through devbox.

### Consequences

- `weg upgrade`, its `--rollback` and `--finish`, its own state machine and its dedicated phase are dropped. The bench-layout phase (10) gains the version-change order, the preflight, the tested going-back steps and the real-Frappe gate, about 0.5 weeks. The app-porting docs page and skill belong to the release and showcase phase (13).
- Backups for a version change live in `.weg/backups/`, outside the site's pruned backup folder, and must be git-ignored. They stay until the user removes them; `doctor` reports their size.
- weg enforces frappe-dependencies itself; nothing else on its path does.
- Timings on a tiny site: environment 52 s, Node 45 s, build 127 s, migrate about 90 s cold, about 5.5 to 6 minutes in all; under 3 minutes warm. Real sites will take longer.

### Confirmation

- **Acceptance scripts against the fake shims:** without `--allow-version-change`, sync exits 3 with `needs_confirmation`, names the flag, and leaves the tree, the state file and every app's refs unchanged; `--dry-run` prints the plan; a second sync after a completed change plans nothing.
- **`scripts/real-frappe-bench.sh`,** in one throwaway container with MariaDB and Redis in the compose project, covers the items below, which phase 0 left open, and records its output in the commit bodies.

The real-Frappe items:

- **The order above, run with weg-managed Redis:** the real-Frappe gate changes a bench with ERPNext and seeded records from 15 to 16 and runs sync. Pass: it ends on v16 with the records intact and every site answering ping, with the app services stopped and Redis up during backup and migrate, and every output saved.
- **Kill points:** killed during migrate, once during model sync and once during patches with no other migrate running, a rerun finishes.
- **Going back:** the documented steps, divided between sync and `weg site restore --from-version-change` as amendment 3 says, return the bench to v15 with the seeded records; `git status --porcelain` is empty in every app and the `/banking` page is gone. This includes a record added after the change being gone, and the final v15 build exiting 0.
- **Results with no saved output from phase 0:** the post-change record check, the v16 serve checks, the v16 `site_config.json` additions and the post-restore record check. The gate above produces them.
- **Concurrent migrate:** the logged concurrent run returned 0, so bench's lock is not shown to block. weg's own per-site lock does not depend on the answer; a rerun with the second migrate started while the first provably holds bench's lock settles it.
- **Switching back from a tree left dirty by `yarn install`.**
- **Toolchain through devbox:** Python 3.14 and Node 24 resolved by devbox, not pyenv and nvm (phase 6's profile check).

## More Information

### Evidence

#### Upstream declarations

```
frappe  v15 requires-python ">=3.11,<3.15"   engines node ">=18"
frappe  v16 requires-python ">=3.14,<3.15"   engines node ">=24"
erpnext v15 [tool.bench.frappe-dependencies] frappe = ">=15.111.0,<16.0.0"
erpnext v16 requires-python ">=3.14"; frappe-dependencies frappe = ">=16.60.0,<17.0.0"; package.json has no engines
erpnext v16 postinstall: "cd banking && yarn install && cd ../islands && yarn install"
version-16 yarn.lock 200 ("# yarn lockfile v1"); pnpm-lock.yaml 404 (frappe and erpnext)
```

#### Branch switch

```
bench switch-to-branch version-16 frappe erpnext      94 s, rc=1
  git remote set-branches upstream '*'; git fetch --all --unshallow
  ERROR: Switching to version-16 will cause upgrade from 15 to 16. Pass --upgrade to confirm
  -> frappe .git now 1.1G, nothing switched
git remote set-branches --add upstream version-16; git fetch --depth 1 upstream version-16
git switch -C version-16 --track upstream/version-16
  erpnext 22 s (.git 46M); frappe 3 s
```

#### Environment, Node and build

```
bench setup requirements --python  (old 3.12 env) -> uv: 3.12.16 does not satisfy Python>=3.14,<3.15
mv env env.v15; mv apps/*/node_modules apps/*/node_modules.v15
uv venv env --seed --link-mode=copy --python 3.14.10
bench setup requirements --python   52 s cold, 4 s warm
bench setup requirements --node     45 s cold, 5 s warm
bench build                         127 s cold, 44 s warm
env 1.4G (old env 765M); frappe node_modules 410M
git -C apps/erpnext status:  M islands/yarn.lock
```

#### Migrate interrupted

```
setsid bench --site S migrate; kill -KILL -<pgid> at 6 s during "Updating DocTypes for frappe : 11%"
  rerun rc=0 90 s, 161 patches; third run rc=0 9 s, 1 patch
lock file left on disk, not held (py-filelock, released when its holder dies)
```

#### Going back: leftovers and assets

```
untracked after v16 build: frappe/public/studio/, studio/frontend/*.d.ts, erpnext/public/banking/, erpnext/www/banking.html; sites/flow-server
assets.json entries 41; files missing before rebuild 36
after the final return to v15: git status --porcelain empty in both apps; 25 s in all (restore 13 s)
```

#### Who enforces frappe-dependencies

```
bench validate-dependencies   (ERPNext on v16, Frappe on v15)
Installed frappe-dependency 'frappe' version '15.129.0' does not satisfy required version '>=16.60.0,<17.0.0'.
rc=1        (both apps on v16: rc=0)
```

Source reads: `bench get-app` calls the same check with `throw=False`. v16 migrate checks redis_cache before running. v16 hourly maintenance prunes downloadable backups. `bench migrate-env` runs `FLUSHALL`. v16 `setup_db.py` warns outside MariaDB 10.6 to 11.8.

### Not verified

- **macOS** (open, not guessed): Python 3.14 and Node 24 through devbox, case-insensitive file system effects on branch switch and `git clean`, venv rename on APFS.
- **The app layout** (the user's own app on a v16-ready branch).
- **The v15 profile in the design** (Python 3.11, Node 20). v15 ran on 3.12 and Node 22.
- **Interrupts** during backup, environment build, Node install and build; migrate killed during `after_migrate`, fixtures or a long ALTER.
- **v16 on MariaDB 10.6,** and v16's minimum Redis version.
- **Whether v16 needs a Flow server process** (`bench flow-server` commands exist).
- **Side effects:** `bench restore` and the scheduler state; the stale `sites/apps.json`.
- **Durations on real-sized sites.**
