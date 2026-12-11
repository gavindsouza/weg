# CLI conventions

The rules every weg command follows. The root command owns the global contract described here ([decision 0028](adr/0028-one-root-for-the-global-contract.md)); each command adds only its own flags.

## Global flags

Global flags may come before or after the subcommand, except that `weg bench` receives everything after `bench` unparsed, so give it weg's flags before the word `bench`.

| Flag | Meaning |
|------|---------|
| `-C, --chdir <dir>` | Run as if weg was started in `<dir>`. Applied before the project is looked up. `weg bench` does not forward it to Frappe. |
| `-q, --quiet` | Drop progress, notes and warnings. Data and failures still print. |
| `-v, --verbose` | Turn on `--debug` for the command, which adds Frappe tracebacks to errors. `-vv` is the same as `-v`. |

There is no global output flag: a global `-o` is a usage error and exits 2. Commands that print data take their own `--json`, and `--jq <expression>` where offered, which implies `--json`. The old log-level, debug-category and config-file flags and the global `-y` are gone too.

## Output

* Data goes to stdout and nothing else does, so `weg ... | jq` and `$(weg ...)` are safe.
* Progress, notes, warnings and errors go to stderr.
* Text output is the same on and off a terminal; only colour follows the terminal, and `NO_COLOR` turns it off.
* `weg version` prints text; `weg version --json` prints `version`, `commit`, `build_date`, `go_version` and `platform`.

## Exit codes

| Code | Meaning |
|------|---------|
| 0 | Success |
| 1 | The command failed |
| 2 | Usage error: unknown command or flag, wrong argument count, no project found |
| 3 | Refused: the command needs a decision it was not given, or the change would lose work |
| 130 | Interrupted (Ctrl-C) |

`weg bench`, `exec`, `py` and `test` exit with the status of the program they ran.

## Errors

Without `--json`, an error is a line `Error: <message>` on stderr, followed by `Hint: <hint>` when there is one. A command run with `--json` or `--jq` prints one JSON object on stderr and nothing on stdout:

```json
{
  "error": "not a weg project: no weg.toml or pyproject.toml with [tool.weg] here or above",
  "code": "no_project",
  "retryable": false
}
```

`code` is stable and meant for scripts, `error` is for people, and `retryable` is true when the same call may succeed later, such as a network failure. `self install-tools` and `completion` have no `--json`.

## Prompts

weg asks a question only when both stdin and stdout are a terminal. Anywhere else it exits 3 and names the flag that answers the question, so a script never hangs.

## Destructive operations

Each destructive command has its own named flag, and without it a terminal is asked and a script exits 3 with nothing changed.

| Command | Flag |
|---------|------|
| `site drop`, `site uninstall-app` | `--destroy` |
| `site restore` onto an existing site | `--overwrite` |
| `remove` | `--yes` |
| `remote push` of deletions | `--allow-delete` |

Show what will be affected before asking. Never default to yes for a destructive action.

## Common flags

| Flag | Purpose |
|------|---------|
| `--site` | Site of the local bench (default: `WEG_SITE`, then the project's default site). `--site` completes from the project's configuration. |
| `--json`, `--jq` | Structured output, on commands that print data. |
| `--dry-run` | Show the plan without applying it, where the command has one. |
| `--debug` | Show tracebacks; `-v` sets it. |

## Credentials

Prefer the environment or the stored login over flags: `WEG_API_KEY` and `WEG_API_SECRET` override what `weg remote login` stored, and `--api-key` and `--api-secret` do the same for one call.

## Environment

| Variable | Purpose |
|----------|---------|
| `WEG_SITE` | Default site of the local bench |
| `WEG_API_KEY`, `WEG_API_SECRET` | Credentials for a remote site |
| `NO_COLOR` | Disable colour |

## Command structure

* Lowercase, kebab-case names: `site backup`, `remote status`.
* Group related commands under a parent: `weg site`, `weg remote`, `weg doc`, `weg db`. An unknown subcommand of a group is a usage error.
* The main target is a positional argument; modifiers are flags.
* Every command has examples in its `--help`, and a golden test holds the text.

## Completion

`weg completion bash|zsh|fish` prints cobra's completion script. Completion reads only local files and never reaches the network or a site.
