# Run as: nix develop -c make check
#
# One command for people, CI and hooks. The Nix dev shell pins every tool.

.DEFAULT_GOAL := check
SHELL := bash
.SHELLFLAGS := -euo pipefail -c

BASE ?= $(shell git merge-base HEAD origin/main 2>/dev/null || git rev-parse HEAD)
TOOLS := go gofmt golangci-lint go-arch-lint deadcode govulncheck shellcheck actionlint zizmor yq jq

.PHONY: check check-fast tools fmt fmt-check vet lint workflows lint-changed arch legacy deadcode confinement gates test test-short build vuln

check: tools fmt-check vet lint workflows arch legacy deadcode confinement gates test build vuln

check-fast: tools fmt-check lint-changed arch test-short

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
	shellcheck scripts/*.sh .claude/hooks/*.sh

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

test:
	go test -race -shuffle=on -count=1 ./...

test-short:
	go test -short -count=1 ./...

build:
	go build -o bin/weg . && bin/weg --version >/dev/null && GOOS=darwin go build ./...

vuln:
	govulncheck ./...
