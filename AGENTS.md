# Invariants

weg is being rebuilt in place, phase by phase (see `docs/adr/`). These rules hold for every change, by people and agents alike.

## Check

- `nix develop -c make check` is the one check. It must pass before every commit.
- `nix develop -c make check-fast` is the quick loop: format, lint of changed code, architecture, short tests.

## Layers

Lower layers never import higher ones; `go-arch-lint` enforces it.

| Layer | Packages |
|---|---|
| 0 | `errs`, `fsutil`, `iostreams`, `frappe/compat` |
| 1 | `run`, `result`, `remote/progress` |
| 2 | `project`, `creds`, `files/*` |
| 3 | `frappe`, `remote/site`, `remote/gitx` |
| 4 | `remote/export`, `frappe/target`, `services`, `toolchain`, `scaffold`, `selfupdate` |
| 5 | `remote/history`, `remote/sitebranch` |
| 6 | `remote/pull`, `remote/push`, `env` |
| 7 | `cli/cmdutil`, `cli/*` |
| test | `_test.go` files only |

Side effects live only in their packages: `os/exec` in `run`; standard streams, `fmt.Print*` and `os.Exit` in `iostreams` and `main`; file writes in `fsutil` and the file writers; cobra in `internal/cli`; YAML, TOML and `net/http` in their owners. `depguard` and `forbidigo` enforce it.

## Frozen contracts

- Output: data on stdout only, chatter on stderr, `--json` and `--jq` for structured output, exit codes 0, 1, 2, 3 and 130, one JSON error shape. Legacy commands that miss it are listed in `acceptance/testdata/xfail.txt` with the phase that fixes them.
- The legacy help goldens and every legacy flag stay unchanged under the bridge, `-C` included.
- The remote scenario tests are never edited outside their phase.
- `legacy.txt` and `acceptance/testdata/xfail.txt` only shrink. Adding an entry, raising a phase, removing a linter or loosening a threshold fails `scripts/gate-compare.sh`.
- Gate files (Makefile, linter and architecture configs, the two lists, workflows, hooks, `scripts/`) need code-owner review; see `.github/CODEOWNERS`.

## Working rules

- No drive-by refactors: a change touches what its task names.
- Every fix lands with a regression test that fails without it.
- `nolint` needs a `// reason`, and new packages carry none.
- `lefthook install` is opt-in: it conflicts with a global `core.hooksPath`.
- Pushes happen by hand after an independent review.
