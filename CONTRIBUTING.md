# Contributing to weg

weg is rebuilt in place and held to a few strict rules. Read the invariants file ([AGENTS.md](AGENTS.md)) before your first change: it lists the layers, the frozen contracts and the working rules, and every change is held to them.

## Set up

Everything runs through the Nix dev shell. Go, the linters, goreleaser, shellcheck, MkDocs and the other tools are pinned in `flake.lock`; do not use a Go from elsewhere.

```bash
nix develop
```

Run one command inside the shell without entering it:

```bash
nix develop -c go test ./internal/errs/...
```

## The check

`nix develop -c make check` is the one check. It must pass before every commit: format, vet, lint, the architecture rules, dead code, the gate self-tests, tests, the command checker for README and docs, the docs build, and the vulnerability scan.

`nix develop -c make check-fast` is the quick loop: format, lint of changed code, architecture and short tests. It does not replace the full check.

## Layers

Lower layers never import higher ones, and side effects live only in the package that owns them (`os/exec` in `run`, standard streams in `iostreams` and `main`, file writes in `fsutil` and the file writers, cobra in `internal/cli`). `go-arch-lint`, `depguard` and `forbidigo` enforce this. The layer table and the owners are in [docs/architecture.md](docs/architecture.md).

## Add a command

1. Write the constructor `NewCmdX(f, runF)` in a package under `internal/cli/<group>`. `f` is the factory; `runF` lets a test replace the run function.
2. Mount it in `internal/cli/root`, in the help group it belongs to.
3. Make sure the package is covered by a component in `.go-arch-lint.yml`, at the layer its imports allow. A Go file outside every component fails the check.
4. Add an acceptance script, `acceptance/testdata/script/<command>*.txtar`, that runs the command against the shims or the fake site and checks stdout, stderr and the exit code. A command that fails under `--json` shows the one JSON error shape.
5. Add the help golden in a `help_*.txtar` script and regenerate it:

   ```bash
   nix develop -c go test ./acceptance -run TestScripts/help_ -update
   ```

   A test fails when a command has no golden, and when a golden is stale.
6. Run `nix develop -c make docs`. It regenerates the command reference from the command tree, and the check fails when the committed reference is stale.
7. Show the command in the docs if users need it. Every fenced `weg ...` line in the README, in this file and under `docs/` is checked against the real command tree, so a flag that does not exist fails the check.

Output follows the frozen contract: data on stdout, chatter on stderr, `--json` and `--jq` for structured output, and exit codes 0, 1, 2, 3 and 130.

## Real Frappe

The unit and acceptance suites use shims and a fake site. Three scripts check weg against real Frappe in disposable docker compose projects. CI does not run them; run them after the last production change of a branch that touches the root, `-C`, error printing, sync or the remote engine, and name the commit they ran on in the pull request.

```bash
nix develop -c scripts/real-frappe.sh 16
nix develop -c scripts/real-frappe-bench.sh
nix develop -c scripts/real-frappe-new.sh
```

- `real-frappe.sh <15|16>` clones, pulls and pushes against a real site built by weg.
- `real-frappe-bench.sh` builds a v15 bench, syncs twice, keeps and drops sites, and changes to v16 with an interruption.
- `real-frappe-new.sh` goes from a bare container to running projects for both layouts.

Rules for these runs:

- **Disk.** A run needs 12 GB free on `/home` and refuses to start with less. Run one at a time.
- **Isolation.** Each run is a compose project named `wegv2-<name>-<random>` with no published ports. Never point a script at a bench, database or redis you care about.
- **Clean-up.** The script removes its project with its volumes on exit. Images it did not pull stay. Never run a docker prune command.

The full description is in [docs/architecture.md](docs/architecture.md).

## Commits and pull requests

- A semantic subject that states the effect (`fix(remote): ...`, `feat(cli): ...`, `docs: ...`), then a short prose body saying why and what changes for a user or maintainer. No file lists. A pull request title reuses the commit subject.
- Every fix lands with a regression test that fails without it.
- No drive-by refactors: a change touches what its task names.
- `nolint` needs a `// reason`, and new packages carry none. The module has none today.
- Each commit passes `make check` on its own. Pure moves and deletions go in their own commit, separate from edits.
- `legacy.txt` and `acceptance/testdata/xfail.txt` only shrink. Adding an entry, raising a phase, removing a linter or loosening a threshold fails `scripts/gate-compare.sh`.
- Gate files (the Makefile, linter and architecture configs, the two lists, workflows, hooks and `scripts/`) need code-owner review; see `.github/CODEOWNERS`.
- Decisions that outlive a change go in an ADR under `docs/adr/`. Plans and specs are not committed; a design goes in an issue.

## Hooks

`lefthook install` is opt-in. It conflicts with a global `core.hooksPath`, so weg does not install it for you. When you use it, it runs `make check` before a push.

## Reporting a vulnerability

Do not open a public issue. See [SECURITY.md](SECURITY.md).
