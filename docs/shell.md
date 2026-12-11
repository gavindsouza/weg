# Shell access

`weg doc`, `weg call`, `weg db`, `weg py`, `weg exec` and `weg bench` are your shell's way into a Frappe site. They replace `weg api`, `weg doctype` and the old `weg doc` subcommands. This page says what each one does, where it runs, what it prints and how it exits.

## Commands

```bash
weg doc get User Administrator                          # one document, as JSON
weg doc list ToDo --filters '{"status":"Open"}' --fields name,description
weg doc new ToDo description="Write the docs"           # prints the new name
weg doc set ToDo x status=Closed                        # prints the name
weg doc delete ToDo x --allow-delete

weg call frappe.ping                                    # a whitelisted method
weg call frappe.client.get doctype=User name=Administrator --json
echo '{"limit":5}' | weg call myapp.api.recent --args -

weg db query 'SELECT name, email FROM tabUser LIMIT 5'
weg db query --write "UPDATE tabToDo SET status = 'Closed' WHERE name = 'x'"
weg db console                                          # the site's database shell

weg py -c 'print(frappe.db.count("User"))'
weg py script.py
echo 'print(frappe.local.site)' | weg py -

weg exec -- ls sites                                    # any program in the bench environment
weg bench migrate                                       # any of Frappe's own commands
```

- **`doc new` and `doc set`** take fields as `key=value` arguments, `--data` (a JSON object, `-` reads standard input), or both; arguments win. A value that parses as JSON is sent as JSON, so `n=3` is a number.
- **`doc list`** prints one name per line, or a header and tab-separated rows when `--fields` names more than `name`. `--limit 0` returns every match.
- **`call`** takes `key=value` arguments or `--args` the same way. A string result prints as itself, null prints nothing, anything else prints as indented JSON.
- **`py`** reads `-c CODE`, a file, or standard input. Positional inline code is not accepted. Changes commit when the code finishes and roll back when it raises.
- **`exec`** runs the program from the current directory with `FRAPPE_BENCH_ROOT` set, and `FRAPPE_SITE` when a site is chosen. Arguments reach it byte for byte. `doc`, `call` and `py` set `FRAPPE_BENCH_ROOT` to the bench too, because Frappe's `get_bench_path` reads it before falling back to the location of its own package, which names another bench when `frappe` is linked by path.
- **`bench`** passes everything after `bench` to Frappe unchanged, flags included. Flags before `bench` (`-C`, `-q`, `-v`) belong to weg and never reach Frappe: `weg -C ~/my-bench bench migrate` runs `bench migrate` in `~/my-bench`, while `weg bench migrate -C x` hands `-C x` to Frappe. A command that acts on one site gets the site from `WEG_SITE` or the project's default unless you pass `--site` yourself.
- **`doc rename` and `doc schema`** do not exist. Use `weg call frappe.client.rename_doc ...` and `weg doc get DocType <name>`.

## What runs where

On a **local bench**, weg starts one small Python helper in the bench's own environment (`env/bin/python`), behind `devbox run` when the bench has a `devbox.json`. The request goes to the helper as JSON on standard input, so no argument is ever turned into Python source. The helper answers on file descriptor 3, or in a temporary reply file when descriptor 3 cannot be trusted, so its standard output and standard error stay free for whatever Frappe or your code prints. [ADR 0015](adr/0015-helper-replies-on-fd-3-or-a-reply-file.md) has the details.

On a **remote site**, with `--url` or from inside an export, `doc` and `call` go over the site's REST API (`/api/resource` and `/api/method`). No helper runs and nothing is installed on the site.

`weg db`, `weg py`, `weg exec` and `weg bench` are local only. Giving them `--url` is a usage error and exits 2.

## Choosing the target

The first match wins:

1. `--url`, a remote site.
2. The export you are inside, when the working directory is in a `weg remote clone`. Its site is the target.
3. The local bench found from the working directory, and its site.

A remote target prints `Using <url> (from --url)` or `Using <url> (the export's site)` on stderr, unless `-q` is given. A local target prints no note.

## Choosing the site

On a local bench the site is, in order:

1. `--site`
2. `WEG_SITE`
3. the site marked `default = true` in the project's configuration
4. the only site, when the configuration lists exactly one

Steps 3 and 4 read only the `[[sites]]` entries, so a `weg.toml` that still carries the `[bench]` table written by `weg init` and `weg convert` works unchanged; an unknown key inside a `[[sites]]` entry is still an error. With several sites and no default, the command exits 2 and names them. A site without a `site_config.json` under `sites/` is a usage error too. `--user` picks the Frappe user (default `Administrator`).

## Credentials for a remote site

Per half (key and secret), the first match wins: `--api-key` and `--api-secret`, then `WEG_API_KEY` and `WEG_API_SECRET`, then the export's own `.weg/credentials.toml`, then the credential `weg remote login` saved for the host. See [credentials](credentials.md).

## Read-only SQL

`db query` runs the statement in a read-only transaction that is rolled back. A statement that writes fails with exit 3 and nothing changes. `--write` lets it run and commits it. The SQL is the argument, or `-` for standard input.

## Deleting

`doc delete` asks on a terminal. Without a terminal it exits 3 and runs nothing unless `--allow-delete` is given. The global `-y` is not read by these commands.

## Standard output is data

Each command prints its result, and only its result, on standard output. Notes, the `Using ...` line, and everything Frappe or an app prints while a call runs go to standard error. A whitelisted method that calls `print` therefore cannot corrupt `weg call ... --json | jq`.

The exception is `weg py`: what your code prints is the command's output, so `print` goes to standard output and warnings and logging go to standard error. `weg exec`, `weg bench` and `weg db console` hand the terminal and both streams to the program.

## `--json` and `--jq`

`doc`, `call` and `db query` take `--json`, which prints the result as JSON, and `--jq EXPR`, which filters it and implies `--json`. Text output and `--json` carry the same data. `doc get` always prints JSON.

```bash
weg doc get ToDo x --jq .status
weg db query 'SELECT COUNT(*) AS n FROM tabToDo' --jq '.[0].n'
```

## Exit codes

| Exit | Meaning |
| --- | --- |
| 0 | Done |
| 1 | Frappe or the site failed, or the code raised in `py` |
| 2 | Wrong usage, including `--url` on a local-only command |
| 3 | Refused: a permission, a stale document, a read-only query that writes, or a delete without confirmation |
| 130 | Interrupted |

`weg exec`, `weg bench` and `weg db console` exit with the status of the program they ran, so a command that exits 7 makes weg exit 7. Ctrl-C goes to that program, not to weg.

A Frappe error shows its exception type and message. `--debug` on `doc`, `call`, `db query` and `py` adds the Python traceback, and so does weg's global `-v` (`-vv` is the same as `-v`).

## No global `-o` flag

weg has no global `-o` flag. `weg -o json ...` is a usage error and exits 2. Each command that prints data takes `--json`, and `--jq` where offered, for structured output: `weg remote status --json`.

## Limits

- **Benches an older weg kept directly in `.weg/`** are not used. In an app layout these commands use the bench in `.weg/bench/`; with an old bench's files directly in `.weg/` they exit 2 with code `old_layout` and the message in [the local environment](local.md), which starts ``<root>/.weg holds a bench made by an older weg, with its files directly in .weg/. ... Run `weg init` in <root> to re-initialise ...``.
