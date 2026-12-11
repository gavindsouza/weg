# Architecture

For contributors. [AGENTS.md](https://github.com/gavindsouza/weg/blob/main/AGENTS.md) holds the rules every change must keep, and [the decision records](adr/README.md) say why. This page says how the pieces fit.

## Layers

Packages sit in numbered layers, and a package imports only from lower layers. `go-arch-lint` checks it from `.go-arch-lint.yml`, which carries the same map.

| Layer | Packages |
|---|---|
| 0 | `errs`, `fsutil`, `iostreams`, `frappe/compat`, `build` |
| 1 | `run`, `result`, `remote/progress` |
| 2 | `project`, `creds`, `files/*` |
| 3 | `frappe`, `remote/site`, `remote/gitx` |
| 4 | `remote/export`, `frappe/target`, `services`, `toolchain` (with `selfupdate`), `scaffold` |
| 5 | `remote/history`, `remote/sitebranch` |
| 6 | `remote/pull`, `remote/push`, `env` |
| 7 | `cli/cmdutil`, `cli/*`, with `cli/root` on top |
| top | `cli`, which only `main` imports |

`selfupdate` shares the `toolchain` component in `.go-arch-lint.yml`: both download a pinned or released binary over HTTPS, check its digest and install it, and both may use only `errs`, `fsutil` and `run`.

A new package is added to the map in the change that creates it, because a Go file outside every component fails the check. `scripts/gate-compare.sh` refuses a change that gives a component a new dependency the base branch lacked, so loosening the map takes a code-owner decision.

## Where side effects live

Each side effect has one owner, and `depguard` and `forbidigo` fail an import or call anywhere else.

| Effect | Owner |
|---|---|
| Starting processes (`os/exec`) | `run` |
| Standard streams, `fmt.Print*`, `os.Exit` | `iostreams`, `main` |
| Writing files | `fsutil` and the file writers under `files/` |
| cobra | `internal/cli` |
| YAML, TOML | the `files/*` packages |
| `net/http` | `remote/site`, `toolchain` and `selfupdate` |

Code above these owners takes a `run.Runner`, an `*iostreams.IOStreams` or a typed file package, so a test can hand it a fake.

## How a command is built

A command is a constructor `NewCmdX(f *cmdutil.Factory, runF func(*XOptions) error) *cobra.Command` in its own package under `internal/cli`.

* An `Options` struct holds everything the command reads: its flags, its arguments, and the streams and functions it takes from the Factory. The constructor binds flags to the struct and builds the options when the command runs.
* When `runF` is not nil the constructor calls it with the filled options and returns, so a test checks flag parsing without running the command. Otherwise it calls the package's `run` function.
* The Factory carries only standard-library typed fields: the streams, the `Runner`, `Getenv`, `Now`, the version stamps and `Chatter`. A command finds its project and builds its credentials from those, so the Factory depends on no package above layer 1.
* Commands that print data take `--json` and `--jq` and write through `result.Write`, which prints indented JSON or runs the jq expression. Data goes to stdout, progress and notes to stderr, and `Chatter` says whether `-q` silenced them.
* Failures are `*errs.Error` values built with `errs.Usage`, `errs.Refused` or `errs.Failure`, each with a stable code, a message and an optional hint. The code maps to the exit status: usage 2, refused 3, anything else 1, interrupt 130.
* Commands return errors and never print or exit. The root prints them once: text with its hint, or the JSON shape `{error, code, retryable}` on stderr when the command ran with `--json` or `--jq`.
* The root owns the global flags `-C`, `-q` and `-v`. It parses the ones before the subcommand itself, so a command that takes its arguments unparsed, such as `bench`, never receives them. `-C` applies before any command looks for its project, and `-v` turns on the command's `--debug`.
* Prompts happen only when `IOStreams.CanPrompt()` is true. Otherwise the command exits 3 and names the flag that answers the question.

## How it is tested

* **Unit tests** call the constructor with a `runF` to check flags and arguments, and call the run function with `iostreams.Test()` for the streams and `run.Fake` for the processes. `run.Fake` fails a test on a call nothing registered and on a registered call that never happened.
* **Acceptance scripts** are testscript `.txtar` files in `acceptance/testdata/script`. Each runs the real binary in process. Every tool weg starts (`devbox`, `uv`, `process-compose`, `bench`, `git`, `gh`, `nix`) is a shim, the only site is the fake one in `acceptance/fakesite_test.go`, and the keyring is a trap, so a script cannot reach the machine's real tools. Besides testscript's commands, scripts use `exits N weg ...` for the exit status, `stdout-json` to check the JSON on stdout and `stderr-error <code>` to check the JSON error shape on stderr.
* **Help goldens** compare the `--help` of every command byte for byte with a golden held in a `help_*.txtar` script. A test in `internal/cli/root` fails when a command has no golden. A change that changes help regenerates them in the same commit: `go test ./acceptance -run TestScripts -update`.
* **The xfail list** `acceptance/testdata/xfail.txt` can name a script that states a contract the code does not meet yet. It is empty, and `scripts/gate-compare.sh` fails a change that adds an entry.
* **Gates** run in `make check`: format, vet, lint, architecture, deadcode, the confinement and gate self-tests, tests, build and vulnerability scan. `make check-fast` is the short loop.

Run everything through the dev shell: `nix develop -c make check`.

## Releases

A release is built by [GoReleaser](https://goreleaser.com/) from `.goreleaser.yaml`: static binaries (CGO off, `-trimpath`, file times from the commit) for Linux amd64 and arm64 and macOS arm64, one archive each, an SBOM per archive and a SHA-256 checksums file. The version, commit and date are stamped into `internal/build`; a `go install` build reads them from Go's build info instead.

`.github/workflows/release.yml` runs on a `v*` tag. It runs `make check`, builds a draft release, attests the checksums file with GitHub's artifact attestation ([decision 0018](adr/0018-attest-release-checksums.md)), checks an archive against the checksums and the attestation, and only then publishes the draft. That is SLSA Build Level 2 and nothing higher; [Install and verify](install.md#verify-a-release) says how a user checks it.

Locally, in the dev shell:

| Target | Does |
|---|---|
| `make snapshot` | the release build into `dist/`, versioned as a snapshot, with nothing published |
| `make docs` | rewrites `docs/reference/commands.md` from the command tree; `make check` fails while it is stale |
| `make docs-site` | builds this site with MkDocs in strict mode, so a broken link or anchor fails |
| `make demos` | renders the VHS tapes in `docs/demos` against shims and a fake site (`nix develop .#demos -c make demos`) |

## Real-Frappe scripts

The unit and acceptance suites use shims and a fake site. Three scripts check weg against real Frappe in disposable docker compose projects, and run in the dev shell because they build a static weg binary first.

| Script | Checks | Time |
|---|---|---|
| `scripts/real-frappe.sh <15\|16>` | `remote clone`, `pull` and `push` against a real site on that version | minutes |
| `scripts/real-frappe-bench.sh` | a v15 bench built by weg, a second sync, sites kept and dropped, the change to v16 interrupted and rerun | about 13 minutes |
| `scripts/real-frappe-new.sh` | a bare machine to running projects: `weg new` for the app and bench layouts, sync, start, doc, test, stop | several minutes |

```bash
nix develop -c scripts/real-frappe.sh 16
nix develop -c scripts/real-frappe-bench.sh
nix develop -c scripts/real-frappe-new.sh
```

Each takes an optional weg binary as its argument; `real-frappe.sh` also takes `--compare-with <reference-binary>`.

When `REAL_FRAPPE_GITHUB_TOKEN` is set (CI passes `github.token`), the container's Nix gets it as a github.com access token through `NIX_CONFIG`, so devbox's GitHub lookups are not rate limited; unset, nothing is passed.

* **Disk.** A run needs 12 GB free on `/home` and refuses to start with less. It stops and removes its container when free space falls under 6 GB, and reports the least it saw.
* **Isolation.** Each run is a compose project named `wegv2-<name>-<random>` with no published ports, so it cannot reach or clash with anything on the host.
* **Clean-up.** On exit the script removes its project with its volumes, and the base image when the run pulled it. Images it did not pull stay.
* **When to run.** After the last production change of a branch that touches the root, `-C`, error printing, sync or the remote engine; CI does not run them. Record the commit they ran on in the pull request.
