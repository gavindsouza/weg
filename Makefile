# Run as: nix develop -c make check
#
# One command for people, CI and hooks. The Nix dev shell pins every tool.

.DEFAULT_GOAL := check
SHELL := bash
.SHELLFLAGS := -euo pipefail -c

BASE ?= $(shell git merge-base HEAD origin/main 2>/dev/null || git rev-parse HEAD)
TOOLS := go gofmt golangci-lint go-arch-lint deadcode govulncheck shellcheck actionlint zizmor yq jq python3 ruff

.PHONY: check check-fast tools fmt fmt-check vet lint workflows lint-changed arch legacy deadcode confinement gates test test-short build vuln helper

check: tools fmt-check vet lint workflows arch legacy deadcode confinement gates helper test build vuln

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
	bash scripts/check-output-usage.sh
	shellcheck scripts/*.sh scripts/real-frappe/*.sh .claude/hooks/*.sh

# --min-severity low skips informational advisories such as release.yml's
# superfluous-actions note.
workflows:
	actionlint
	zizmor --offline --min-severity low .github/workflows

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

test-short:
	go test -short -count=1 ./...

build:
	go build -o bin/weg . && bin/weg --version >/dev/null && GOOS=darwin go build ./...

vuln:
	govulncheck ./...
