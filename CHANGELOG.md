# Changelog

## v0.1.1 (2026-12-12)

### Fixed

- An app pinned to a tag in `weg.toml` (`branch = "v15.121.0"`) stays on it: a checkout detached at the tag's commit is on its pin, so a second `sync` plans nothing, an existing bench at its tags is adopted and `weg doctor` passes. A switch to a tag fetches the tag and detaches at it, and `sync --update` leaves a tag pin where it is.
- `weg sync` pins process-compose 1.122.0 in `devbox.json`. v0.1.0 pinned 1.124.0, which devbox cannot resolve (`process-compose@1.124.0: package not found`), so no bench could be built or adopted.

## v0.1.0 (2026-12-12)

weg is rebuilt around two ideas: git history for a remote Frappe site, and a local environment built from a few lines of config. The rebuild changes the command surface, the config files, the stored state and the exit codes. Nothing from the 0.0.1 alphas is kept as an alias.

### Breaking changes

**Removed commands**

- `weg create` is replaced by `weg new` (an app by default, a bench with `--bench`).
- `weg run` is gone; use `weg exec`, `weg py` or `weg bench`.
- `weg upgrade` is gone; change the version in the config and run `weg sync --allow-version-change`. `weg sync --update` replaces `weg update`.
- `weg mcp`, `weg cloud` and the docker, image and container commands are gone. weg builds no images and has no MCP server or cloud mode.
- `weg workspace` is gone. A clone no longer leaves an expanded workspace; the tree is clean.
- `weg api` and `weg doctype` are gone, and `weg doc` has only `get`, `list`, `new`, `set` and `delete`. `weg doc rename` and `weg doc schema` are not built: use `weg call frappe.client.rename_doc` and `weg doc get DocType <name>`.
- The `weg self` stubs are gone. `self` has `install-tools` and `update`.

**Removed flags**

- The global `-o` is gone. Use `--json` and `--jq`.
- `-vvv` and `--log-level` are gone. `-v` turns on `--debug`, and `-vv` is the same.
- The global `-y` is gone; it did nothing. Commands that ask have their own flags.
- `weg version --apps` is gone.
- `weg sync --destroy` is gone. Dropping a site is `weg site drop`, and removing an app from a site is `weg site uninstall-app`; sync only reports what a config change leaves behind.
- `weg remote status --remote` is gone. Status is offline.
- Destructive commands that cannot ask (no terminal) now exit 3 unless given their flag: `--destroy`, `--overwrite`, `--yes`, `--allow-delete` or `--allow-version-change`.

**Config**

- `weg.toml`, the `[tool.weg]` table in `pyproject.toml` and `.weg/site.toml` are read and written by one loader. A `weg.toml` with a `[bench]` table keeps working.
- The default site is read from the `[[sites]]` entries. A typo inside a `[[sites]]` entry is an error.
- An old `sync =` key in `.weg/site.toml` fails the load. Remove it by hand.
- A project root is the nearest directory with a marker. Two markers in one directory is `ambiguous_project`.
- Narrowing `[scope]` keeps the files of the dropped modules and warns once.

**Credentials**

- Credentials are keyed by host, not by URL. Old files stay readable.
- The secret lives in the system keyring when one is usable, otherwise in `~/.config/weg/credentials.toml` with owner-only permissions. `store = "file"` or `"keyring"` at the top of the file, or `WEG_CREDENTIALS_STORE`, overrides the choice.
- A forced keyring that is not available is `keyring_unavailable`, exit 3. `remote pull` without credentials is exit 2, `no_credentials`. A headless logout of a keyring-recorded site is refused.
- The private-repository auth helper is dropped.

**State**

- `.weg/state.json` from an older weg is refused. Run `weg init`, which renames it.
- The site branch `weg/site/<name>` replaces the push baseline file as the record of what the site has. `.weg/last_push_commit` stays as a mirror of its tip.
- A bench kept directly in `.weg/` (the old app layout) is refused with exit 2 and code `old_layout`. `weg init` moves it to `.weg/old` after a yes; its sites are not carried over. Existing exports are re-cloned and benches re-initialised.
- Backups go to `.weg/backups/<site>/`. Benches made by an older weg keep MariaDB 10.11; sync never lowers the pin in `devbox.json`.

**Exit codes and errors**

- Exit codes are 0 (success), 1 (failure), 2 (usage or missing input), 3 (refused, nothing changed) and 130 (interrupted). They replace the older codes. A child's own status passes through for `bench`, `exec`, `py` and `test`.
- An unknown command, subcommand or flag, and a wrong argument count, exit 2 with nothing on stdout.
- Under `--json` every failure is one object on stderr: `{error, code, retryable}`. Errors print once as `Error: ...`, with the hint on the next line.
- Data goes to stdout and everything else to stderr. `weg doc delete`, `db query` writes and removal of child table rows need confirmation or a flag.
- `-C <dir>` is applied before the project is found. Before `bench` it belongs to weg; after `bench` it reaches Frappe unchanged.
- `weg doctor` outside a project exits 0 when the tools are present.

**Versions and platforms**

- Frappe v13 and v14 are dropped. weg supports v15 and v16.
- Linux is the first platform and macOS is supported second. There is no Windows build.
- Shell completion covers bash, zsh and fish.

### Added

- **Remote site history.** `weg remote clone`, `pull`, `push`, `sync` and `status` keep a site's customisations in git over REST with an API key, with no helper app on the site. One Version becomes one commit, with the author and date of the change, and deletions come from Deleted Document rows. Pull streams commits into git with `fast-import`, so a long history replays in seconds.
- **Site branch.** Pull replays onto `weg/site/<name>` and fast-forwards or merges it into your branch. A conflict stops in git's own conflict state. Refusals (`uncommitted_changes`, `site_branch_behind`, `unknown_push_baseline`) exit 3 and change nothing.
- **Scope.** `[scope]` chooses the modules a clone tracks.
- **The 404 rule.** A document is deleted locally only when the site says it is gone.
- **Flow types.** Flow Tools, Skills, Agents and Triggers are tracked and pushed in dependency order, with `missing_link_target` and `doctype_missing` refusals.
- **Push preflight.** A document changed or deleted on the site is `site_changed`, exit 3, naming the documents; `--force` sends edits but never deletions. Writes carry `modified`, so a race gets Frappe's 417 and is reported as a conflict. A partial failure lists what was written, failed and not sent.
- **Shell access.** `weg doc`, `db`, `call`, `py`, `exec` and `bench` against a remote site (`--url`) or the local bench, with one stable target order and stable error codes. `db query` is read-only unless given `--write`.
- **Local environment.** `weg new` and `weg init` build the environment for both layouts: an app repository (the app is linked into `.weg/bench`) and a bench. `weg sync` prints its plan with a reason for each step, then carries it out; a second sync plans nothing. `start`, `stop`, `status` and `logs` run services under process-compose on a unix socket, so closing the terminal leaves the bench running. `weg site` has `new`, `list`, `use`, `install-app`, `uninstall-app`, `backup`, `restore`, `drop` and `browse`.
- **Testing.** `weg test` runs an app's tests, and `weg test --frappe 15,16` runs them on both versions in benches kept under `.weg/test/<version>`; `--rm` removes them. weg sets `CI=1` so Frappe 15 reports failures.
- **Version change.** Edit the version, then `weg sync --allow-version-change`. An interrupted change continues where it stopped, and setting the old version goes back once every site is backed up.
- **Tools.** `weg self install-tools` installs pinned, checksum-verified devbox and uv under `$XDG_DATA_HOME/weg/tools/bin`, and reports Nix.
- **Self update.** `weg self update` finds the latest release without credentials, verifies the checksum (and the attestation when `gh` is present) before replacing the binary, and keeps the old one until the new one runs. `--check` only reports. It refuses a binary managed by Nix or a package manager.
- **Install script.** `scripts/install.sh` installs to `~/.local/bin`, verifies the checksum and, when `gh` is installed, the attestation. It never uses sudo and never edits shell files.
- **Releases.** Static binaries for linux amd64, linux arm64 and darwin arm64, built with a stamped version, commit and date, and a checksums file with a GitHub build attestation (SLSA Build Level 2). `go install` builds report their version from Go build info.
- **Docs site.** A site built from `docs/` with a generated command reference, a comparison with bench, Pilot, frappectl and the built-in site MCP, a porting guide for v15 to v16, a known limitations page and the decision records. Demos and an app-porting skill ship with it.
- `weg doctor` checks nix, devbox and uv before any project exists. Help is grouped as Start, Local environment, Remote sites, Shell access and weg itself.

### Fixed

- Ctrl-C cancels in-flight site requests and exits 130.
- `weg api put` without `modified` no longer fails before any request; the read-first behaviour now belongs to `weg doc set`.
- A killed daemon is reported as stopped by `status`, and `stop` returns only once every recorded process has exited and never signals another bench.
- `start` refuses while processes from a killed daemon still run, and names them.
- The asset watcher runs again by default (`--no-watch` turns it off), and `process-compose.override.yaml` is read again.
- Apps written with dotted keys (`erpnext.url = ...`) sync like any other, and each app's `[tool.bench.dev-dependencies]` are installed.
- Long Text edits keep their newlines, and Code, JSON and HTML Editor values replay byte for byte.
- Overlapping pulls neither repeat nor skip a Version.
- An aborted fast-import stream ends cleanly instead of leaving a crash report.
- State files are written atomically.
- Helper launches set `FRAPPE_BENCH_ROOT`.

### Known limitations

See [docs/known-limitations.md](docs/known-limitations.md).
