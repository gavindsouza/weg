# Invariants

These rules hold for every change, by people and agents alike. `docs/architecture.md` explains how the tree is built; `docs/adr/` records why.

## Check

- `nix develop -c make check` is the one check. It must pass before every commit.
- `nix develop -c make check-fast` is the quick loop: format, lint of changed code, architecture, short tests.

## Layers

Lower layers never import higher ones; `go-arch-lint` enforces it through `.go-arch-lint.yml`.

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
| test | `_test.go` files only |

Side effects live only in their packages: `os/exec` in `run`; standard streams, `fmt.Print*` and `os.Exit` in `iostreams` and `main`; file writes in `fsutil` and the file writers; cobra in `internal/cli`; YAML and TOML in the `files/*` packages; `net/http` in `remote/site`, `toolchain` and `selfupdate`. `depguard` and `forbidigo` enforce it.

## Frozen contracts

- Output: data on stdout only, chatter on stderr, `--json` and `--jq` for structured output. There is no global `-o`.
- Exit codes are 0, 1, 2, 3 and 130. The child's own status passes through for `bench`, `exec`, `py` and `test`.
- A failure under `--json` or `--jq` prints the one JSON error shape `{error, code, retryable}` on stderr and nothing on stdout.
- Help goldens change only in the change that changes the help.
- The remote scenario tests are never edited outside the change that alters remote behaviour.
- `legacy.txt` and `acceptance/testdata/xfail.txt` stay empty. Adding an entry fails `scripts/gate-compare.sh`.
- Gate files (Makefile, linter and architecture configs, the two lists, workflows, hooks, `scripts/`) need code-owner review; see `.github/CODEOWNERS`. Removing a linter or loosening a threshold fails `scripts/gate-compare.sh`.

## Working rules

- No drive-by refactors: a change touches what its task names.
- Every fix lands with a regression test that fails without it.
- `nolint` needs a `// reason`, and new packages carry none.
- `lefthook install` is opt-in: it conflicts with a global `core.hooksPath`.
- Pushes happen by hand after an independent review.
- Repo skills live in .claude/skills/ (port-frappe-app: porting an app from v15 to v16).
