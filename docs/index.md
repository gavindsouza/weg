# weg

weg is git for your Frappe site: it keeps a remote site's customisations in git history, pulled and sent back over REST with an API key and no helper app on the site. It also builds Frappe v15 and v16 environments that you can reproduce through Nix and devbox.

weg is at v0.1.1, a patch release on v0.1.0, the first release after the 0.0.1 alphas. Interfaces may still change before 1.0. [Install and verify](install.md) covers the install script, `go install` and Nix.

## A remote site, in git

Clone a site, read what changed on it and by whom, edit a document, check what a push would send, then push.

![weg remote clone, git log --stat, git diff, then weg remote push --dry-run and weg remote push against a site](demos/remote-history.gif)

```sh
weg remote clone https://erp.example.com catalog
cd catalog
git log --stat                                  # one commit per change the site recorded
$EDITOR custom/server_script/greet.py           # edit a Server Script's code
git commit -am 'greet: say hello'
weg remote push --dry-run                       # would update Server Script Greet
weg remote push                                 # updated Server Script Greet
```

Every commit names the files it changed, because the history is replayed from the site's own Version log. `--dry-run` sends nothing. A push refuses when the site changed a document you also changed, so it does not overwrite a colleague's edit unseen. The export holds DocTypes, custom fields, scripts, reports, print formats, workflows, notifications and Flow types, one file per document. Start with [Cloning and pulling a site](remote.md), then [Pushing](push.md) and [Credentials](credentials.md).

## A local environment

A project is a directory with a `weg.toml` or a `pyproject.toml`. `weg new` writes one and builds the bench; `weg sync` makes the machine match the file.

```sh
weg new my_app
cd my_app
weg start
weg test --frappe 15,16
```

The toolchain comes from Nix and devbox, so the same file gives the same environment on another machine. To move a bench from Frappe 15 to 16, change the version in the file and run `weg sync --allow-version-change`; [Changing the Frappe version](version-change.md) covers the backups and the way back. [Local environment](local.md), [Services](services.md), [Sites](sites.md) and [Testing](test.md) cover the daily commands.

## Shell access

The same commands reach into the project's bench or a remote site without leaving the project directory.

```sh
weg bench --help
weg py --help
weg doc --help
```

[Shell access](shell.md) lists them.

## Where to go next

- [Install and verify](install.md): the install script, `go install`, Nix, checking a release, `weg self update` and completion.
- [Getting started](getting-started.md): the two layouts and a first project.
- [Concepts](concepts.md): layouts, the plan that `weg sync` works from, and remote history.
- [How weg compares](comparison.md) with bench, Pilot, frappectl and Frappe's built-in site MCP server.
- [Known limitations](known-limitations.md).
- [Command reference](reference/commands.md), [Architecture](architecture.md) and the [decision records](adr/README.md).
