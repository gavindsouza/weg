#!/usr/bin/env bash
# Stop hook: run the fast check before the agent hands control back. On a
# failure it prints the tail of the output and exits 2, which keeps the
# agent working. A second stop in a row (stop_hook_active) passes, so a
# check that cannot be fixed never loops.
set -euo pipefail

input="$(cat)"
if [[ "$(jq -r '.stop_hook_active // false' <<<"$input" 2>/dev/null || echo false)" == true ]]; then
	exit 0
fi

root="${CLAUDE_PROJECT_DIR:-$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)}"
cd "$root"

out="$(mktemp)"
trap 'rm -f "$out"' EXIT

if [[ -n "${IN_NIX_SHELL:-}" ]]; then
	cmd=(make check-fast)
else
	cmd=(nix develop -c make check-fast)
fi

if ! "${cmd[@]}" >"$out" 2>&1; then
	echo "make check-fast failed; last 40 lines:" >&2
	tail -n 40 "$out" >&2
	exit 2
fi
