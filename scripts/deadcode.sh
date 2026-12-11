#!/usr/bin/env bash
# Fails when strict code holds a function nothing reaches, tests included.
# Findings in legacy.txt paths are dropped; deadcode itself always exits 0.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

# One alternation of every legacy path regex, matched against the file part
# of each finding (the text before the first colon).
legacy="$(scripts/legacy.sh regex | paste -sd'|' -)"
report="$(deadcode -test ./...)"

strict="$(LEGACY="$legacy" awk '
	{
		file = $0
		sub(/:.*/, "", file)
		if (ENVIRON["LEGACY"] != "" && file ~ ENVIRON["LEGACY"]) next
		print
	}
' <<<"$report")"

if [[ -n "$strict" ]]; then
	printf '%s\n' "$strict"
	printf 'deadcode: unreachable functions outside legacy.txt; delete them or reach them\n' >&2
	exit 1
fi
