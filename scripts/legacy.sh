#!/usr/bin/env bash
# Reads legacy.txt, the one list of legacy paths, and derives every gate
# exclusion from it.
#
# Usage: scripts/legacy.sh [-f FILE] <command> [args]
#   paths              one legacy path per line
#   entries            lines of "<path> <phase>"
#   is-legacy <path>   exit 0 when the path is covered by an entry
#   regex              golangci-lint path regexes, one per entry
#   globs              go-arch-lint package globs for the legacy component
#   gen                rewrite every generated block in the repository
#   check              validate the list, the generated blocks and the dependency rule
#   classify <rev>     label each .go file changed since <rev> (informational)
#   shrink-only <old> <new>
#                      exit 1 when list <new> adds a path or raises a phase
#
# -f FILE reads another copy of the list, for example the base branch's.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
list="$root/legacy.txt"

begin_marker='# BEGIN GENERATED legacy paths: edit legacy.txt, then run scripts/legacy.sh gen'
end_marker='# END GENERATED legacy paths'

die() {
	printf 'legacy: %s\n' "$*" >&2
	exit 1
}

usage() {
	sed -n '5,17s/^# \{0,1\}//p' "${BASH_SOURCE[0]}" >&2
	exit 2
}

# entries_raw prints "<lineno> <path> <phase> <reason>" for each entry line.
entries_raw() {
	[[ -r "$list" ]] || die "cannot read $list"
	awk '
		/^[[:space:]]*(#|$)/ { next }
		{
			reason = ""
			if (NF >= 3) {
				reason = $0
				sub(/^[[:space:]]*[^[:space:]]+[[:space:]]+[^[:space:]]+[[:space:]]+/, "", reason)
			}
			printf "%d\t%s\t%s\t%s\n", NR, $1, (NF >= 2 ? $2 : ""), reason
		}
	' "$list"
}

cmd_paths() {
	entries_raw | cut -f2
}

cmd_entries() {
	entries_raw | awk -F'\t' '{ print $2, $3 }'
}

# to_regex turns one entry path into an anchored golangci-lint path regex.
to_regex() {
	local escaped
	escaped="$(printf '%s' "$1" | sed 's/[][\.*^()+?{}|$]/\\&/g')"
	if [[ "$1" == */ ]]; then
		printf '^%s\n' "$escaped"
	else
		printf '^%s$\n' "$escaped"
	fi
}

cmd_regex() {
	local path
	while IFS= read -r path; do
		to_regex "$path"
	done < <(cmd_paths)
}

# cmd_globs prints the go-arch-lint "in" globs of the legacy component. A
# directory entry yields the directory and its subtree. go-arch-lint maps
# whole packages, so a file entry yields its directory only when every
# non-test Go file there is legacy; otherwise the package stays strict and
# the file is exempt from golangci-lint and deadcode alone.
cmd_globs() {
	local path dir file seen=" " whole
	while IFS= read -r path; do
		if [[ "$path" == */ ]]; then
			printf '%s\n%s/**\n' "${path%/}" "${path%/}"
			continue
		fi
		[[ "$path" == *.go ]] || continue
		dir="$(dirname "$path")"
		[[ "$seen" == *" $dir "* ]] && continue
		seen+="$dir "
		whole=0
		for file in "$root/$dir"/*.go; do
			[[ -f "$file" && "$file" != *_test.go ]] || continue
			if ! cmd_is_legacy "${file#"$root"/}"; then
				whole=0
				break
			fi
			whole=1
		done
		[[ "$whole" -eq 1 ]] && printf '%s\n' "$dir"
	done < <(cmd_paths)
	return 0
}

cmd_is_legacy() {
	[[ $# -eq 1 ]] || usage
	local target="${1#./}" path
	while IFS= read -r path; do
		if [[ "$path" == */ ]]; then
			[[ "$target" == "$path"* ]] && return 0
		else
			[[ "$target" == "$path" ]] && return 0
		fi
	done < <(cmd_paths)
	return 1
}

# gen_targets lists the files that hold at least one generated block.
gen_targets() {
	grep -rlE --exclude-dir=.git --exclude-dir=bin --exclude-dir=vendor \
		"^[[:space:]]*# BEGIN GENERATED legacy paths" "$root" | sort || true
}

# render prints file $1 with each generated block refilled from the list:
# package globs in the go-arch-lint config, path regexes everywhere else.
# A block with no items holds "[]", so its key stays an empty YAML list.
render() {
	local items
	if [[ "$(basename "$1")" == .go-arch-lint.yml ]]; then
		items="$(cmd_globs)"
	else
		items="$(cmd_regex)"
	fi
	# ENVIRON, unlike awk -v, keeps the backslashes in the regexes.
	ITEMS="$items" BEGIN_MARKER="$begin_marker" END_MARKER="$end_marker" FILE="${1#"$root"/}" awk '
		function trim(s) { sub(/^[[:space:]]+/, "", s); return s }
		BEGIN { begin = ENVIRON["BEGIN_MARKER"]; end = ENVIRON["END_MARKER"]; items = ENVIRON["ITEMS"]; file = ENVIRON["FILE"] }
		inblock && trim($0) == end { inblock = 0; print; next }
		inblock { next }
		trim($0) == begin {
			print
			indent = $0
			sub(/[^[:space:]].*$/, "", indent)
			n = split(items, r, "\n")
			printed = 0
			for (i = 1; i <= n; i++) if (r[i] != "") { print indent "- " r[i]; printed++ }
			if (!printed) print indent "[]"
			inblock = 1
			next
		}
		{ print }
		END { if (inblock) { print file ": generated block has no end marker" > "/dev/stderr"; exit 1 } }
	' "$1"
}

cmd_gen() {
	local file tmp
	while IFS= read -r file; do
		tmp="$(mktemp)"
		if ! render "$file" >"$tmp"; then
			rm -f "$tmp"
			die "could not render ${file#"$root"/}"
		fi
		cat "$tmp" >"$file"
		rm -f "$tmp"
	done < <(gen_targets)
}

# check_entries validates format, phases, existence and overlaps.
check_entries() {
	local fails=0 lineno path phase reason
	while IFS=$'\t' read -r lineno path phase reason; do
		local at="legacy.txt:$lineno"
		if [[ ! "$phase" =~ ^([2-9]|1[0-3])$ ]]; then
			printf '%s: phase must be an integer from 2 to 13, got "%s"\n' "$at" "$phase" >&2
			fails=1
		fi
		if [[ -z "$reason" ]]; then
			printf '%s: %s has no reason\n' "$at" "$path" >&2
			fails=1
		fi
		if [[ "$path" == /* || "$path" == ./* || "$path" == *..* ]]; then
			printf '%s: %s must be relative to the repository root\n' "$at" "$path" >&2
			fails=1
		elif [[ "$path" == */ ]]; then
			if [[ ! -d "$root/$path" ]]; then
				printf '%s: directory %s does not exist\n' "$at" "$path" >&2
				fails=1
			fi
		elif [[ ! -f "$root/$path" ]]; then
			if [[ -d "$root/$path" ]]; then
				printf '%s: %s is a directory; write it as %s/\n' "$at" "$path" "$path" >&2
			else
				printf '%s: file %s does not exist\n' "$at" "$path" >&2
			fi
			fails=1
		fi
	done < <(entries_raw)

	# In sorted order, a path that prefixes another prefixes its successor.
	local overlaps
	overlaps="$(cmd_paths | LC_ALL=C sort | awk '
		NR > 1 && index($0, prev) == 1 { printf "%s overlaps %s\n", prev, $0 }
		{ prev = $0 }
	')"
	if [[ -n "$overlaps" ]]; then
		printf 'legacy.txt: entries overlap or repeat:\n%s\n' "$overlaps" >&2
		fails=1
	fi
	return "$fails"
}

# check_blocks fails when any generated block differs from a fresh gen.
check_blocks() {
	local fails=0 file tmp
	while IFS= read -r file; do
		tmp="$(mktemp)"
		if ! render "$file" >"$tmp"; then
			fails=1
		elif ! diff -u --label "${file#"$root"/}" --label "after gen" "$file" "$tmp" >&2; then
			printf '%s: generated block is stale; run scripts/legacy.sh gen\n' "${file#"$root"/}" >&2
			fails=1
		fi
		rm -f "$tmp"
	done < <(gen_targets)
	return "$fails"
}

# check_legacy_deps enforces the dependency rule of .go-arch-lint.yml:
# besides legacy itself, a component may list legacy in mayDependOn only
# when every package it maps is on the legacy list, so with an empty list
# no component may list it. A directory "in" path is tested as a
# directory, so a directory entry covers its subtree.
check_legacy_deps() {
	local fails=0 config="$root/.go-arch-lint.yml" comp path n
	command -v yq >/dev/null || die "the dependency rule check needs yq"
	while IFS= read -r comp; do
		[[ "$comp" == legacy ]] && continue
		n=0
		while IFS= read -r path; do
			n=$((n + 1))
			path="${path%/\*\*}"
			path="${path%/}"
			if ! cmd_is_legacy "$path/"; then
				printf '.go-arch-lint.yml: component %s may not depend on legacy: %s is not on the legacy list\n' \
					"$comp" "$path" >&2
				fails=1
			fi
		done < <(COMP="$comp" yq -r '.components[strenv(COMP)].in | ((select(tag == "!!seq") | .[]), select(tag == "!!str"))' "$config")
		if [[ "$n" -eq 0 ]]; then
			printf '.go-arch-lint.yml: component %s may not depend on legacy: it maps no path\n' "$comp" >&2
			fails=1
		fi
	done < <(yq -r '(.deps // {}) | to_entries | .[] | select((.value.mayDependOn // []) | any_c(. == "legacy")) | .key' "$config")
	return "$fails"
}

# check verifies the list, the generated blocks and the dependency rule. Go
# files that are neither legacy nor in a known strict package are caught by
# go-arch-lint, whose components name every strict package, so this script
# does not keep a second copy of that map.
cmd_check() {
	local fails=0
	check_entries || fails=1
	check_blocks || fails=1
	check_legacy_deps || fails=1
	[[ "$fails" -eq 0 ]] || die "check failed"
	printf 'legacy: %d entries, generated blocks up to date, dependency rule holds\n' "$(cmd_paths | wc -l)"
}

cmd_classify() {
	[[ $# -eq 1 ]] || usage
	local base="$1" files file phase
	if ! files="$(cd "$root" && {
		git diff --name-only --diff-filter=d "$base" --
		git ls-files -o --exclude-standard
	} | grep '\.go$' | LC_ALL=C sort -u)"; then
		files=""
	fi
	if [[ -z "$files" ]]; then
		printf 'classify: no .go files changed since %s\n' "$base"
		return 0
	fi
	while IFS= read -r file; do
		if cmd_is_legacy "$file"; then
			phase="$(phase_of "$file")"
			printf 'legacy (phase %s): %s\n' "$phase" "$file"
		else
			printf 'strict: %s\n' "$file"
		fi
	done <<<"$files"
	return 0
}

# phase_of prints the phase of the entry covering path $1.
phase_of() {
	local path phase
	while read -r path phase; do
		if [[ "$path" == */ && "$1" == "$path"* ]] || [[ "$1" == "$path" ]]; then
			printf '%s\n' "$phase"
			return 0
		fi
	done < <(cmd_entries)
}

# cmd_shrink_only compares two lists in this format, such as the base and
# head copies of legacy.txt or of the acceptance xfail list. It prints one
# line per entry of <new> that is not in <old>, or whose phase is later than
# in <old>, and exits 1 when there is any. An entry that narrows a directory
# entry of <old> to a path inside it, at no later phase, is not an addition.
cmd_shrink_only() {
	[[ $# -eq 2 ]] || usage
	local old new fails=0 path phase oldpath oldphase found
	old="$(list="$1" cmd_entries)" || die "cannot read $1"
	new="$(list="$2" cmd_entries)" || die "cannot read $2"
	while read -r path phase; do
		[[ -n "$path" ]] || continue
		found=""
		while read -r oldpath oldphase; do
			if [[ "$path" == "$oldpath" ]]; then
				found="$oldphase"
				break
			fi
			[[ "$oldpath" == */ && "$path" == "$oldpath"* ]] && found="$oldphase"
		done <<<"$old"
		if [[ -z "$found" ]]; then
			printf 'added: %s\n' "$path"
			fails=1
		elif [[ ! "$phase" =~ ^[0-9]+$ || ! "$found" =~ ^[0-9]+$ ]] || ((10#$phase > 10#$found)); then
			printf 'phase raised: %s from %s to %s\n' "$path" "$found" "$phase"
			fails=1
		fi
	done <<<"$new"
	return "$fails"
}

main() {
	local args=()
	while [[ $# -gt 0 ]]; do
		case "$1" in
		-f)
			[[ $# -ge 2 ]] || usage
			list="$(cd "$(dirname "$2")" && pwd)/$(basename "$2")"
			shift 2
			;;
		-h | --help) usage ;;
		*)
			args+=("$1")
			shift
			;;
		esac
	done
	[[ ${#args[@]} -ge 1 ]] || usage
	local cmd="${args[0]}"
	args=("${args[@]:1}")
	case "$cmd" in
	paths) cmd_paths ;;
	entries) cmd_entries ;;
	is-legacy) cmd_is_legacy "${args[@]}" ;;
	regex) cmd_regex ;;
	globs) cmd_globs ;;
	gen) cmd_gen ;;
	check) cmd_check ;;
	classify) cmd_classify "${args[@]}" ;;
	shrink-only) cmd_shrink_only "${args[@]}" ;;
	*) usage ;;
	esac
}

main "$@"
