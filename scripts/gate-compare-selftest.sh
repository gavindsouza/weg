#!/usr/bin/env bash
# Proves scripts/gate-compare.sh bites. On a scratch repository holding a
# copy of the working tree, it commits the tree as the base, then for each
# case commits one edit on top, runs the gate comparison against the base
# and checks its exit status and message. Loosening edits must fail; edits
# that keep or tighten a gate must pass.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# The scratch repository must not see the caller's git setup, including a
# hook's GIT_DIR.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_OBJECT_DIRECTORY GIT_COMMON_DIR
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1

g() {
	git -c user.name=gate -c user.email=gate@example.invalid -c commit.gpgsign=false \
		-c core.hooksPath=/dev/null -c init.defaultBranch=base "$@"
}

# Copy tracked and untracked files, skipping tracked files deleted locally,
# so the self-test checks the working tree's gates before they are committed.
(cd "$root" && git ls-files -co --exclude-standard | while IFS= read -r f; do
	[[ -e "$f" ]] && printf '%s\n' "$f"
done | tar -cf - -T -) | tar -xf - -C "$tmp"
cd "$tmp"

# Fixtures the cases rely on, so they do not depend on the real legacy list
# or layer map: a legacy package, and a component zzbridge that lists a
# component with anyProjectDeps, as the bridge to legacy code once did.
mkdir -p internal/zzlegacy
printf 'package zzlegacy\n' >internal/zzlegacy/zz.go
printf 'internal/zzlegacy/ 12 self-test fixture\n' >>legacy.txt
scripts/legacy.sh gen
yq -i '.components.zzold.in = "internal/zzold" | .components.zzbridge.in = "internal/zzbridge" |
	.deps.zzold.anyProjectDeps = true | .deps.zzbridge.mayDependOn = ["errs", "zzold"]' .go-arch-lint.yml

g init -q
g add -A
g commit -qm base
base="$(g rev-parse HEAD)"
g checkout -q --detach

zz_go() {
	mkdir -p internal/zz
	printf 'package zz\n\nfunc f() error { return nil }\n\nfunc g() {\n\tf() %s\n}\n' "$1" >internal/zz/zz.go
}

# Each case edits the tree; the table below names it, its expected exit
# status and a regex its output must match.
case_funlen_unlisted() { yq -i 'del(.linters.enable[] | select(. == "funlen"))' .golangci.yml; }
case_funlen_raised() { sed -i 's/^\(      lines:\) 60$/\1 200/' .golangci.yml; }
case_exclusion_rule() {
	yq -i '.linters.exclusions.rules += [{"path": "^internal/run/", "linters": ["errcheck"]}]' .golangci.yml
}
case_depguard_exempt() { yq -i '.linters.settings.depguard.rules.process.files += ["!**/internal/zz/**"]' .golangci.yml; }
case_legacy_added() {
	printf 'main.go 13 the entry point\n' >>legacy.txt
	scripts/legacy.sh gen
}
case_legacy_phase() { sed -i 's|^\(internal/zzlegacy/ *\)12 |\113 |' legacy.txt; }
case_xfail_added() { printf 'zz_new 13 a new expected failure\n' >>acceptance/testdata/xfail.txt; }
case_nolint_bare() { zz_go '//nolint:errcheck'; }
case_vuln_dropped() { sed -i '/^check:/s/ vuln$//' Makefile; }
case_race_removed() { sed -i 's/ -race / /' Makefile; }
case_golangci_deleted() { rm .golangci.yml; }
case_ci_continue() { yq -i '.jobs.check["continue-on-error"] = true' .github/workflows/ci.yml; }
case_owner_removed() { sed -i '\|^/Makefile |d' .github/CODEOWNERS; }
case_legacy_removed() {
	sed -i '\|^internal/zzlegacy/ |d' legacy.txt
	scripts/legacy.sh gen
}
case_linter_enabled() { sed -i 's/^    - wastedassign$/&\n    - whitespace/' .golangci.yml; }
case_funlen_lowered() { sed -i 's/^\(      lines:\) 60$/\1 50/' .golangci.yml; }
case_nolint_reason() { zz_go '//nolint:errcheck // closing a read-only file'; }
case_component_added() {
	cat >>.go-arch-lint.yml <<-'EOF'
		  zz:
		    mayDependOn:
		      - errs
	EOF
	yq -i '.components.zz.in = "internal/zz"' .go-arch-lint.yml
}
# bridge_component adds a component zz for package directory $1 that lists
# legacy, which only packages on the legacy list may do.
bridge_component() {
	mkdir -p "$1"
	printf 'package zz\n' >"$1/zz.go"
	cat >>.go-arch-lint.yml <<-'EOF'
		  zz:
		    mayDependOn:
		      - errs
		      - legacy
	EOF
	ZZ_IN="$1" yq -i '.components.zz.in = strenv(ZZ_IN)' .go-arch-lint.yml
}
case_bridge_strict() { bridge_component internal/zz; }
case_bridge_legacy_pkg() { bridge_component internal/zzlegacy/zz; }
# internal/cli was once exempt as the bridge; it now gets the same rule.
case_bridge_cli() { yq -i '.deps.cli.mayDependOn += ["legacy"]' .go-arch-lint.yml; }
# The dep_gained cases add components that exist only in head and make an
# existing component depend on them.
case_dep_gained_existing() { yq -i '.deps.site.mayDependOn += ["gitx"]' .go-arch-lint.yml; }
case_dep_gained_new_subset() {
	cat >>.go-arch-lint.yml <<-'EOF'
		  zz:
		    mayDependOn:
		      - errs
		      - fsutil
	EOF
	yq -i '.components.zz.in = "internal/zz" | .deps.site.mayDependOn += ["zz"]' .go-arch-lint.yml
}
case_dep_gained_new_wider() {
	cat >>.go-arch-lint.yml <<-'EOF'
		  zz:
		    mayDependOn:
		      - errs
		      - run
	EOF
	yq -i '.components.zz.in = "internal/zz" | .deps.fsutil.mayDependOn += ["zz"]' .go-arch-lint.yml
}
case_dep_gained_new_chain() {
	cat >>.go-arch-lint.yml <<-'EOF'
		  yy:
		    mayDependOn:
		      - errs
		  zz:
		    mayDependOn:
		      - errs
		      - yy
	EOF
	yq -i '.components.yy.in = "internal/yy" | .components.zz.in = "internal/zz" |
		.deps.site.mayDependOn += ["zz"]' .go-arch-lint.yml
}
case_dep_gained_new_anyproject() {
	cat >>.go-arch-lint.yml <<-'EOF'
		  zz:
		    anyProjectDeps: true
	EOF
	yq -i '.components.zz.in = "internal/zz" | .deps.site.mayDependOn += ["zz"]' .go-arch-lint.yml
}
# zzbridge could reach every project package at base through zzold, so a
# new component may reach any base component, but an existing component
# gained directly still loosens the map.
case_dep_gained_new_via_anyproject() {
	cat >>.go-arch-lint.yml <<-'EOF'
		  zz:
		    mayDependOn:
		      - errs
		      - site
		      - gitx
	EOF
	yq -i '.components.zz.in = "internal/zz" | .deps.zzbridge.mayDependOn += ["zz"]' .go-arch-lint.yml
}
case_dep_gained_existing_via_anyproject() { yq -i '.deps.zzbridge.mayDependOn += ["site"]' .go-arch-lint.yml; }

cases=(
	"funlen_unlisted|1|linters\.enable no longer lists funlen"
	"funlen_raised|1|funlen\.lines loosened from 60 to 200"
	"exclusion_rule|1|linters\.exclusions\.rules gained .*errcheck"
	"depguard_exempt|1|depguard rule process exempts !\*\*/internal/zz/\*\*"
	"legacy_added|1|legacy\.txt: added: main\.go"
	"legacy_phase|1|legacy\.txt: phase raised: internal/zzlegacy/ from 12 to 13"
	"xfail_added|1|xfail\.txt: added: zz_new"
	"nolint_bare|1|internal/zz/zz\.go:6: nolint without a // reason"
	"vuln_dropped|1|check no longer depends on vuln"
	"race_removed|1|Makefile: no longer runs -race"
	"golangci_deleted|1|\.golangci\.yml: gate file deleted"
	"ci_continue|1|no job runs 'nix develop -c make check' without continue-on-error"
	"owner_removed|1|CODEOWNERS: lost the line '/Makefile "
	"legacy_removed|0|no gate loosened"
	"linter_enabled|0|no gate loosened"
	"funlen_lowered|0|no gate loosened"
	"nolint_reason|0|no gate loosened"
	"component_added|0|no gate loosened"
	"bridge_strict|1|component zz may not depend on legacy: internal/zz is not on the legacy list"
	"bridge_legacy_pkg|0|no gate loosened"
	"bridge_cli|1|component cli may not depend on legacy: internal/cli is not on the legacy list"
	"dep_gained_existing|1|component site mayDependOn gained gitx$"
	"dep_gained_new_subset|0|no gate loosened"
	"dep_gained_new_wider|1|component fsutil mayDependOn gained zz \\(zz reaches run, which fsutil may not\\)"
	"dep_gained_new_chain|0|no gate loosened"
	"dep_gained_new_anyproject|1|component site mayDependOn gained zz \\(zz reaches anyProjectDeps, which site may not\\)"
	"dep_gained_new_via_anyproject|0|no gate loosened"
	"dep_gained_existing_via_anyproject|1|component zzbridge mayDependOn gained site$"
)

printf '%-36s %-6s %-6s %s\n' case want got result
failed=0
for entry in "${cases[@]}"; do
	IFS='|' read -r name want pattern <<<"$entry"
	"case_$name" >/dev/null
	g add -A
	g commit -qm "$name"
	got=0
	out="$(scripts/gate-compare.sh "$base" 2>&1)" || got=$?
	result=ok
	if [[ "$got" != "$want" ]] || ! grep -qE -- "$pattern" <<<"$out"; then
		result=WRONG
		failed=1
	fi
	printf '%-36s %-6s %-6s %s\n' "$name" "$want" "$got" "$result"
	if [[ "$result" != ok || -n "${GATE_SELFTEST_VERBOSE:-}" ]]; then
		printf '  expected output matching: %s\n' "$pattern"
		while IFS= read -r line; do
			printf '  | %s\n' "$line"
		done <<<"$out"
	fi
	g checkout -qf "$base"
	g clean -fdq
done

if [[ "$failed" -ne 0 ]]; then
	printf 'gate-compare self-test: some cases went the wrong way\n' >&2
	exit 1
fi
printf 'gate-compare self-test: %d cases, every loosening failed and every allowed edit passed\n' "${#cases[@]}"
