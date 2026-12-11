#!/usr/bin/env bash
# Fails when HEAD loosens a gate relative to a base revision, such as the
# pull request's base branch. It compares the committed gate files of HEAD
# with their copies at the merge base, checks the nolint comments that HEAD
# adds, and runs scripts/legacy.sh check.
#
# Usage: scripts/gate-compare.sh <base-rev>
#
# Prints one line per violation and exits 1 when there is any, 2 when it
# cannot run. A gate file absent at the merge base has nothing to compare
# and passes; a gate file deleted by HEAD fails.
#
# Gates may only tighten here. The deliberate way to loosen one is
# described in docs/maintainers/github-settings.md.
#
# A component may gain a dependency on a component that is new in HEAD only
# when everything the new component may reach, following other new
# components, was already within the depending component's reach at base.
# A component that listed a component with anyProjectDeps at base could
# already reach every project package, so for it only the new component's
# own flags and vendor use are judged.
set -euo pipefail
export LC_ALL=C

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

gate_files=(
	Makefile
	.golangci.yml
	.go-arch-lint.yml
	legacy.txt
	acceptance/testdata/xfail.txt
	.github/workflows/ci.yml
	.github/CODEOWNERS
	lefthook.yml
)

# Fragments of the check that must stay in the Makefile once present.
make_fragments=(
	-race
	-shuffle=on
	'golangci-lint run'
	'go-arch-lint check'
	scripts/deadcode.sh
	govulncheck
	scripts/confinement-selftest.sh
	scripts/gate-compare-selftest.sh
	'go vet'
	'gofmt -l'
)

# Direction table for settings under .linters.settings of .golangci.yml:
#   setting | rule | golangci-lint's default when the setting is unset
# max        an integer that must not increase, nor drop to 0 or below,
#            which turns the check off or back to its default
# octal-max  a file mode that must not increase
# keep-true  must not go from true to false
# keep-false must not go from false to true
# Any other number or boolean under .linters.settings that changes fails
# until it is added here with its direction.
thresholds=(
	'funlen.lines|max|60'
	'funlen.statements|max|40'
	'gocognit.min-complexity|max|30'
	'gocyclo.min-complexity|max|30'
	'nestif.min-complexity|max|5'
	'lll.line-length|max|120'
	'gosec.config.G301|octal-max|0750'
	'gosec.config.G302|octal-max|0600'
	'gosec.config.G306|octal-max|0600'
	'nolintlint.require-explanation|keep-true|false'
	'nolintlint.require-specific|keep-true|false'
	'nolintlint.allow-unused|keep-false|false'
	'exhaustive.default-signifies-exhaustive|keep-false|false'
	'errcheck.check-type-assertions|keep-true|false'
)

violations=0

violation() {
	printf 'FAIL %s\n' "$*"
	violations=$((violations + 1))
}

die() {
	printf 'gate-compare: %s\n' "$*" >&2
	exit 2
}

# list <file> <yq-expr> prints the expression's values, sorted and unique.
list() {
	yq -r "$2" "$1" | sort -u
}

# added and removed print the values of <yq-expr> that head gained or lost.
added() {
	comm -13 <(list "$1" "$3") <(list "$2" "$3")
}

removed() {
	comm -23 <(list "$1" "$3") <(list "$2" "$3")
}

# setting <file> <dotted.path> reads a leaf under .linters.settings, so
# keys with dashes need no quoting by the caller.
setting() {
	local expr=".linters.settings" key
	local IFS=.
	for key in $2; do
		expr+="[\"$key\"]"
	done
	yq -r "$expr" "$1"
}

# strip_generated drops the generated legacy blocks. Their entries are
# judged through legacy.txt instead.
strip_generated() {
	awk '
		{ t = $0; sub(/^[[:space:]]+/, "", t) }
		index(t, "# BEGIN GENERATED legacy paths") == 1 { skip = 1; next }
		index(t, "# END GENERATED legacy paths") == 1 { skip = 0; next }
		!skip
	' "$1"
}

compare_golangci_lists() {
	local b="$1" h="$2" sb="$3" sh="$4" x e
	for x in linters formatters; do
		while IFS= read -r e; do
			violation ".golangci.yml: $x.enable no longer lists $e"
		done < <(removed "$b" "$h" "(.$x.enable // [])[]")
		while IFS= read -r e; do
			violation ".golangci.yml: $x.exclusions.paths gained $e outside the generated legacy block"
		done < <(added "$sb" "$sh" "(.$x.exclusions.paths // [])[]")
	done
	while IFS= read -r e; do
		violation ".golangci.yml: linters.disable gained $e"
	done < <(added "$b" "$h" '(.linters.disable // [])[]')
	while IFS= read -r e; do
		violation ".golangci.yml: linters.settings.gosec.excludes gained $e"
	done < <(added "$b" "$h" '(.linters.settings.gosec.excludes // [])[]')
	while IFS= read -r e; do
		violation ".golangci.yml: forbidigo no longer forbids $e"
	done < <(removed "$b" "$h" '(.linters.settings.forbidigo.forbid // [])[] |
		((select(tag == "!!map") | .pattern), select(tag == "!!str"))')
	while IFS= read -r e; do
		violation ".golangci.yml: linters.exclusions.rules gained $e"
	done < <(comm -13 \
		<(yq -o=json -I=0 '(.linters.exclusions.rules // [])[]' "$b" | jq -cS . | sort -u) \
		<(yq -o=json -I=0 '(.linters.exclusions.rules // [])[]' "$h" | jq -cS . | sort -u))
}

compare_golangci_scalars() {
	local b="$1" h="$2" bv hv x
	local -A rank=([none]=0 [standard]=1 [all]=2 [null]=1)
	bv="$(yq -r '.linters.default' "$b")"
	hv="$(yq -r '.linters.default' "$h")"
	if [[ "$bv" != "$hv" ]] && [[ -z "${rank[$bv]:-}" || -z "${rank[$hv]:-}" || "${rank[$hv]}" -lt "${rank[$bv]}" ]]; then
		violation ".golangci.yml: linters.default moved from $bv to $hv (order: none < standard < all)"
	fi
	bv="$(yq -r '.run.tests' "$b")"
	hv="$(yq -r '.run.tests' "$h")"
	if [[ "$bv" != false && "$hv" == false ]]; then
		violation ".golangci.yml: run.tests went from true to false"
	fi
	for x in max-issues-per-linter max-same-issues; do
		bv="$(yq -r ".issues[\"$x\"]" "$b")"
		hv="$(yq -r ".issues[\"$x\"]" "$h")"
		if [[ "$bv" == 0 && "$hv" != 0 ]]; then
			violation ".golangci.yml: issues.$x changed from 0 to $hv"
		fi
	done
}

compare_depguard() {
	local b="$1" h="$2" rule e bv hv
	while IFS= read -r rule; do
		export RULE="$rule"
		if [[ "$(yq -r '(.linters.settings.depguard.rules // {}) | has(strenv(RULE))' "$h")" != true ]]; then
			violation ".golangci.yml: depguard rule $rule was removed"
			continue
		fi
		while IFS= read -r e; do
			violation ".golangci.yml: depguard rule $rule no longer denies $e"
		done < <(removed "$b" "$h" '(.linters.settings.depguard.rules[strenv(RULE)].deny // [])[] | .pkg')
		while IFS= read -r e; do
			if [[ "$e" == '!'* ]]; then
				violation ".golangci.yml: depguard rule $rule exempts $e"
			fi
		done < <(added "$b" "$h" '(.linters.settings.depguard.rules[strenv(RULE)].files // [])[]')
		while IFS= read -r e; do
			if [[ "$e" != '!'* ]]; then
				violation ".golangci.yml: depguard rule $rule no longer covers $e"
			fi
		done < <(removed "$b" "$h" '(.linters.settings.depguard.rules[strenv(RULE)].files // [])[]')
		bv="$(yq -r '.linters.settings.depguard.rules[strenv(RULE)].list-mode' "$b")"
		hv="$(yq -r '.linters.settings.depguard.rules[strenv(RULE)].list-mode' "$h")"
		[[ "$bv" == "$hv" ]] || violation ".golangci.yml: depguard rule $rule list-mode changed from $bv to $hv"
	done < <(list "$b" '(.linters.settings.depguard.rules // {}) | keys | .[]')
	unset RULE
}

# octal prints the decimal value of a file mode such as 0755 or 0o755.
octal() {
	local v="${1#0o}"
	[[ "$v" =~ ^[0-7]+$ ]] || return 1
	printf '%d\n' "$((8#$v))"
}

compare_thresholds() {
	local b="$1" h="$2" entry path rule def bv hv bn hn
	for entry in "${thresholds[@]}"; do
		IFS='|' read -r path rule def <<<"$entry"
		bv="$(setting "$b" "$path")"
		hv="$(setting "$h" "$path")"
		[[ "$bv" == null ]] && bv="$def"
		[[ "$hv" == null ]] && hv="$def"
		[[ "$bv" == "$hv" ]] && continue
		case "$rule" in
		max)
			if [[ ! "$bv" =~ ^-?[0-9]+$ || ! "$hv" =~ ^-?[0-9]+$ ]] ||
				((hv > bv || (hv <= 0 && bv > 0))); then
				violation ".golangci.yml: $path loosened from $bv to $hv"
			fi
			;;
		octal-max)
			if ! bn="$(octal "$bv")" || ! hn="$(octal "$hv")" || ((hn > bn)); then
				violation ".golangci.yml: $path loosened from $bv to $hv"
			fi
			;;
		keep-true)
			if [[ "$bv" == true ]]; then
				violation ".golangci.yml: $path went from true to $hv"
			fi
			;;
		keep-false)
			if [[ "$bv" == false ]]; then
				violation ".golangci.yml: $path went from false to $hv"
			fi
			;;
		esac
	done
}

# leaves prints "<path>=<value>" for every number and boolean under
# .linters.settings that the direction table does not name.
leaves() {
	local known
	known="$(printf '%s\n' "${thresholds[@]}" | cut -d'|' -f1)"
	yq -r '.linters.settings // {} | .. |
		select(tag == "!!int" or tag == "!!float" or tag == "!!bool") |
		(path | .[2:] | join(".")) + "=" + tostring' "$1" |
		awk -F= -v known="$known" '
			BEGIN { n = split(known, k, "\n"); for (i = 1; i <= n; i++) skip[k[i]] = 1 }
			!($1 in skip)
		' | sort -u
}

compare_unknown_settings() {
	local b="$1" h="$2" path value enabled
	local -A head_leaves=()
	while IFS='=' read -r path value; do
		head_leaves[$path]="$value"
	done < <(leaves "$h")
	enabled=" $(list "$b" '(.linters.enable // [])[]' | tr '\n' ' ') "
	while IFS='=' read -r path value; do
		if [[ "${head_leaves[$path]-<unset>}" != "$value" ]]; then
			violation ".golangci.yml: unknown setting changed: $path from $value to ${head_leaves[$path]-<unset>}: add it to the direction table"
		fi
		unset 'head_leaves[$path]'
	done < <(leaves "$b")
	# A leaf new to a linter that base already ran is a change too; a newly
	# enabled linter brings its settings freely.
	for path in "${!head_leaves[@]}"; do
		if [[ "$enabled" == *" ${path%%.*} "* ]]; then
			violation ".golangci.yml: unknown setting changed: $path from <unset> to ${head_leaves[$path]}: add it to the direction table"
		fi
	done
}

compare_golangci() {
	strip_generated "$1" >"$1.stripped"
	strip_generated "$2" >"$2.stripped"
	compare_golangci_lists "$1" "$2" "$1.stripped" "$2.stripped"
	compare_golangci_scalars "$1" "$2"
	compare_depguard "$1" "$2"
	compare_thresholds "$1" "$2"
	compare_unknown_settings "$1" "$2"
}

# known_component <file> <name> succeeds when <file> names component <name>
# under components or deps.
known_component() {
	[[ "$(NAME="$2" yq -r '((.components // {}) | has(strenv(NAME))) or
		((.deps // {}) | has(strenv(NAME)))' "$1")" == true ]]
}

# contained <base> <head> <c> <e> succeeds when everything component <e>
# may reach in head, component <c> could already reach at base. A new
# component that <e> depends on is followed in turn; the caller's seen set
# stops a cycle. On failure it sets the caller's reach to the first thing
# <c> may not reach.
contained() {
	local b="$1" h="$2" c="$3" e="$4" x d
	local -a more
	[[ -n "${seen[$e]:-}" ]] && return 0
	seen[$e]=1
	for x in anyProjectDeps anyVendorDeps; do
		if [[ "$(DEP="$e" yq -r ".deps[strenv(DEP)].$x" "$h")" == true ]]; then
			reach="$x"
			return 1
		fi
	done
	mapfile -t more < <(comm -23 \
		<(DEP="$e" list "$h" '(.deps[strenv(DEP)].mayDependOn // [])[]') \
		<(DEP="$c" list "$b" '(.deps[strenv(DEP)].mayDependOn // [])[]'))
	for d in "${more[@]}"; do
		if known_component "$b" "$d"; then
			[[ -n "$any_reach" ]] && continue
			reach="$d"
			return 1
		fi
		if ! known_component "$h" "$d"; then
			reach="$d"
			return 1
		fi
		contained "$b" "$h" "$c" "$d" || return 1
	done
	mapfile -t more < <(comm -23 \
		<(DEP="$e" list "$h" '(.deps[strenv(DEP)].canUse // [])[]') \
		<(DEP="$c" list "$b" '(.deps[strenv(DEP)].canUse // [])[]'))
	if ((${#more[@]} > 0)); then
		reach="${more[0]}"
		return 1
	fi
}

# gained_dep judges entry <e> that head added to component <c>'s <x>
# (mayDependOn or canUse). A component that exists only in head is accepted
# in mayDependOn when it reaches nothing <c> could not reach at base; any
# other gained entry loosens the layer map.
gained_dep() {
	local b="$1" h="$2" c="$3" x="$4" e="$5" reach='' any_reach='' d
	local -A seen=()
	if [[ "$x" == mayDependOn ]] && ! known_component "$b" "$e" && known_component "$h" "$e"; then
		# contained reads any_reach through dynamic scope.
		while IFS= read -r d; do
			if [[ "$(DEP="$d" yq -r '.deps[strenv(DEP)].anyProjectDeps' "$b")" == true ]]; then
				any_reach="$d"
				break
			fi
		done < <(DEP="$c" list "$b" '(.deps[strenv(DEP)].mayDependOn // [])[]')
		if ! contained "$b" "$h" "$c" "$e"; then
			violation ".go-arch-lint.yml: component $c $x gained $e ($e reaches $reach, which $c may not)"
		fi
		return 0
	fi
	violation ".go-arch-lint.yml: component $c $x gained $e"
}

compare_archlint() {
	local b="$1" h="$2" x e c bv hv
	for x in exclude excludeFiles; do
		while IFS= read -r e; do
			violation ".go-arch-lint.yml: $x gained $e"
		done < <(added "$b" "$h" "(.$x // [])[]")
	done
	bv="$(yq -r '.allow.depOnAnyVendor' "$b")"
	hv="$(yq -r '.allow.depOnAnyVendor' "$h")"
	if [[ "$bv" != true && "$hv" == true ]]; then
		violation ".go-arch-lint.yml: allow.depOnAnyVendor went from false to true"
	fi
	bv="$(yq -r '.allow.deepScan' "$b")"
	hv="$(yq -r '.allow.deepScan' "$h")"
	if [[ "$bv" != false && "$hv" == false ]]; then
		violation ".go-arch-lint.yml: allow.deepScan went from true to false"
	fi
	while IFS= read -r c; do
		[[ "$c" == legacy ]] && continue
		export COMPONENT="$c"
		for x in mayDependOn canUse; do
			while IFS= read -r e; do
				gained_dep "$b" "$h" "$c" "$x" "$e"
			done < <(added "$b" "$h" "(.deps[strenv(COMPONENT)].$x // [])[]")
		done
		for x in anyProjectDeps anyVendorDeps; do
			bv="$(yq -r ".deps[strenv(COMPONENT)].$x" "$b")"
			hv="$(yq -r ".deps[strenv(COMPONENT)].$x" "$h")"
			if [[ "$bv" != true && "$hv" == true ]]; then
				violation ".go-arch-lint.yml: component $c turned on $x"
			fi
		done
	done < <(list "$b" '(.deps // {}) | keys | .[]')
	unset COMPONENT
}

compare_shrink_only() {
	local out rc=0 e
	out="$(scripts/legacy.sh shrink-only "$2" "$3")" || rc=$?
	while IFS= read -r e; do
		if [[ -n "$e" ]]; then
			violation "$1: $e"
		fi
	done <<<"$out"
	if [[ "$rc" -ne 0 && -z "$out" ]]; then
		violation "$1: scripts/legacy.sh shrink-only could not compare the lists"
	fi
}

# check_prereqs prints the prerequisites of the Makefile's check target.
check_prereqs() {
	awk '
		{ while (/\\$/ && (getline next_line) > 0) { sub(/\\$/, ""); $0 = $0 " " next_line } }
		/^check[[:space:]]*:/ && !/^check[[:space:]]*:+=/ {
			sub(/^check[[:space:]]*:+/, ""); sub(/[;#].*/, ""); print
		}
	' "$1" | tr -s ' \t' '\n' | sed '/^$/d' | sort -u
}

compare_makefile() {
	local b="$1" h="$2" e
	while IFS= read -r e; do
		violation "Makefile: check no longer depends on $e"
	done < <(comm -23 <(check_prereqs "$b") <(check_prereqs "$h"))
	for e in "${make_fragments[@]}"; do
		if grep -v '^[[:space:]]*#' "$b" | grep -qF -- "$e" && ! grep -v '^[[:space:]]*#' "$h" | grep -qF -- "$e"; then
			violation "Makefile: no longer runs $e"
		fi
	done
}

# blocking_steps <file> <regex> counts the steps that run a command matching
# the regex in a job and step that may not fail without failing the run.
blocking_steps() {
	PATTERN="$2" yq -r '[.jobs // {} | .[] |
		select((.["continue-on-error"] // false) == false) | (.steps // [])[] |
		select((.["continue-on-error"] // false) == false) |
		select((.run // "") | test(strenv(PATTERN)))] | length' "$1"
}

compare_ci() {
	local b="$1" h="$2" pr
	local make_check='(?m)nix develop -c make check( |$)' gates='scripts/gate-compare\.sh'
	if (($(blocking_steps "$b" "$make_check") > 0 && $(blocking_steps "$h" "$make_check") == 0)); then
		violation ".github/workflows/ci.yml: no job runs 'nix develop -c make check' without continue-on-error"
	fi
	if (($(blocking_steps "$b" "$gates") > 0 && $(blocking_steps "$h" "$gates") == 0)); then
		violation ".github/workflows/ci.yml: no job runs scripts/gate-compare.sh without continue-on-error"
	fi
	pr='.on | (tag == "!!map" and has("pull_request")) or
		(tag == "!!seq" and any_c(. == "pull_request")) or (tag == "!!str" and . == "pull_request")'
	if [[ "$(yq -r "$pr" "$b")" == true && "$(yq -r "$pr" "$h")" != true ]]; then
		violation ".github/workflows/ci.yml: the pull_request trigger was removed"
	fi
}

# owner_lines prints CODEOWNERS rules with comments and spacing normalised.
owner_lines() {
	sed -e 's/#.*//' -e 's/[[:space:]][[:space:]]*/ /g' -e 's/^ //' -e 's/ $//' "$1" | sed '/^$/d' | sort -u
}

compare_codeowners() {
	local e
	while IFS= read -r e; do
		violation ".github/CODEOWNERS: lost the line '$e'"
	done < <(comm -23 <(owner_lines "$1") <(owner_lines "$2"))
}

# compare_nolint fails each nolint directive added since the merge base
# that has no "// reason" after it, legacy files included.
compare_nolint() {
	local e
	while IFS= read -r e; do
		violation "$e: nolint without a // reason"
	done < <(git diff -U0 --no-color --no-ext-diff --src-prefix=a/ --dst-prefix=b/ "$1" HEAD -- '*.go' | awk '
		/^\+\+\+ / { file = substr($0, 7); next }
		/^@@ / { split($3, r, ","); n = substr(r[1], 2) + 0; next }
		/^\+/ {
			line = substr($0, 2)
			if (match(line, /\/\/[[:space:]]*nolint/)) {
				rest = substr(line, RSTART + RLENGTH)
				if (rest !~ /\/\/[[:space:]]*[^[:space:]]/) printf "%s:%d\n", file, n
			}
			n++
		}
	')
}

compare_file() {
	local file="$1" b="$2" h="$3"
	case "$file" in
	.golangci.yml) compare_golangci "$b" "$h" ;;
	.go-arch-lint.yml) compare_archlint "$b" "$h" ;;
	legacy.txt | acceptance/testdata/xfail.txt) compare_shrink_only "$file" "$b" "$h" ;;
	Makefile) compare_makefile "$b" "$h" ;;
	.github/workflows/ci.yml) compare_ci "$b" "$h" ;;
	.github/CODEOWNERS) compare_codeowners "$b" "$h" ;;
	*) ;;
	esac
}

main() {
	[[ $# -eq 1 ]] || die "usage: scripts/gate-compare.sh <base-rev>"
	local mb tmp file
	mb="$(git merge-base HEAD "$1")" || die "no merge base between HEAD and $1"
	tmp="$(mktemp -d)"
	# shellcheck disable=SC2064 # expand tmp now, while it is set
	trap "rm -rf '$tmp'" EXIT
	printf 'gate-compare: HEAD %s against merge base %s of %s\n' \
		"$(git rev-parse --short HEAD)" "$(git rev-parse --short "$mb")" "$1"

	for file in "${gate_files[@]}"; do
		if ! git cat-file -e "$mb:$file" 2>/dev/null; then
			printf 'note %s: new gate file, nothing to compare\n' "$file"
			continue
		fi
		if ! git cat-file -e "HEAD:$file" 2>/dev/null; then
			violation "$file: gate file deleted"
			continue
		fi
		mkdir -p "$tmp/base/$(dirname "$file")" "$tmp/head/$(dirname "$file")"
		git show "$mb:$file" >"$tmp/base/$file"
		git show "HEAD:$file" >"$tmp/head/$file"
		printf 'compare %s\n' "$file"
		compare_file "$file" "$tmp/base/$file" "$tmp/head/$file"
	done
	compare_nolint "$mb"
	scripts/legacy.sh check >/dev/null || violation "legacy.txt: scripts/legacy.sh check failed"

	if ((violations > 0)); then
		printf 'gate-compare: %d violation(s): HEAD loosens a gate\n' "$violations"
		exit 1
	fi
	printf 'gate-compare: no gate loosened\n'
}

main "$@"
