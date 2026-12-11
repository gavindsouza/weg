# Run as: nix develop -c make check
#
# One command for people, CI and hooks. The Nix dev shell pins every tool.

.DEFAULT_GOAL := check
SHELL := bash
.SHELLFLAGS := -euo pipefail -c

BASE ?= $(shell git merge-base HEAD origin/main 2>/dev/null || git rev-parse HEAD)
TOOLS := go gofmt golangci-lint go-arch-lint deadcode govulncheck shellcheck actionlint zizmor yq jq python3 ruff goreleaser mkdocs

.PHONY: check check-fast tools fmt fmt-check vet lint workflows release-config lint-changed arch legacy deadcode confinement gates test test-short build vuln helper snapshot docs docs-site demos

check: tools fmt-check vet lint workflows release-config arch legacy deadcode confinement gates helper docs-site test build vuln

check-fast: tools fmt-check lint-changed arch helper test-short

tools:
	@for t in $(TOOLS); do \
		command -v "$$t" >/dev/null || { echo "missing $$t: run inside the Nix dev shell: nix develop -c make $(or $(MAKECMDGOALS),check)" >&2; exit 1; }; \
	done

fmt:
	gofmt -w .
	golangci-lint fmt

fmt-check:
	test -z "$$(gofmt -l .)"
	golangci-lint fmt --diff

vet:
	go vet ./...

lint:
	golangci-lint run ./...
	shellcheck scripts/*.sh scripts/real-frappe/*.sh .claude/hooks/*.sh

# --min-severity low skips informational advisories such as release.yml's
# superfluous-actions note.
workflows:
	actionlint
	zizmor --offline --min-severity low .github/workflows

release-config:
	goreleaser check

# A local release build in dist/ with nothing published. Not part of check.
snapshot:
	goreleaser release --snapshot --clean --skip=publish

lint-changed:
	golangci-lint run --new-from-rev=HEAD ./...

arch:
	go-arch-lint check

legacy:
	scripts/legacy.sh check
	scripts/legacy.sh classify $(BASE)

deadcode:
	scripts/deadcode.sh

confinement:
	scripts/confinement-selftest.sh

# Proves the gate comparison bites. CI runs the comparison itself against
# the pull request's base: scripts/gate-compare.sh <base-rev>.
gates:
	scripts/gate-compare-selftest.sh

# The embedded helper runs inside the bench's Python, so it has its own
# lint, format check and pytest suite.
helper:
	ruff check --no-cache internal/frappe/helper
	ruff format --no-cache --check internal/frappe/helper
	PYTHONDONTWRITEBYTECODE=1 python3 -m pytest -q -p no:cacheprovider internal/frappe/helper/tests

test:
	go test -race -shuffle=on -count=1 ./...

# Rewrites docs/reference/commands.md from the command tree. make test fails
# while the committed reference is stale.
docs:
	go test ./internal/cli/root -run '^TestCommandReference$$' -count=1 -args -update-reference

# Builds the documentation site from docs/ with mkdocs.yml. Strict mode
# fails on a broken internal link or anchor. SITE_DIR keeps the output;
# without it the site goes to a temporary directory that is removed.
# No --quiet: in mkdocs 1.6 it also hides the warnings strict mode counts,
# so a broken link would pass.
SITE_DIR ?=
docs-site:
	@out="$(SITE_DIR)"; \
	if [ -z "$$out" ]; then out="$$(mktemp -d)"; trap 'rm -rf -- "$$out"' EXIT; fi; \
	NO_MKDOCS_2_WARNING=1 PYTHONDONTWRITEBYTECODE=1 mkdocs build --strict --site-dir "$$out"

# Renders the VHS tapes in docs/demos to GIFs beside them, inside the
# acceptance harness: shims, a fake site and a temporary HOME. Not part of
# check. Run as: nix develop .#demos -c make demos
# DEMOS_TEXT keeps the text transcripts; without it they go to a temporary
# directory that is removed.
DEMOS_TEXT ?=
demos:
	@avail="$$(df -Pk /home | awk 'NR == 2 { print $$4 }')"; \
	if [ "$$avail" -lt $$((10 * 1024 * 1024)) ]; then \
		echo "make demos needs 10 GB free on /home; $$((avail / 1024 / 1024)) GB are" >&2; exit 1; \
	fi; \
	text="$(DEMOS_TEXT)"; \
	if [ -z "$$text" ]; then text="$$(mktemp -d)"; trap 'rm -rf -- "$$text"' EXIT; fi; \
	go test ./acceptance -run '^TestDemos$$' -count=1 -timeout 30m -args -demos=$(abspath docs/demos) -demos-text="$$text"

test-short:
	go test -short -count=1 ./...

build:
	go build -o bin/weg . && bin/weg --version >/dev/null && GOOS=darwin go build ./...

vuln:
	govulncheck ./...
