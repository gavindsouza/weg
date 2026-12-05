#!/usr/bin/env bash
# PreToolUse hook for Bash: deny git push. This is the simplest sound form
# of the push block; no review-marker convention exists yet.
set -euo pipefail

input="$(cat)"
cmd="$(jq -r '.tool_input.command // ""' <<<"$input" 2>/dev/null || true)"

if [[ "$cmd" =~ git[[:space:]]+([^;\&\|]*[[:space:]])?push([[:space:]]|$) ]]; then
	echo 'pushes happen by hand after an independent review' >&2
	exit 2
fi
exit 0
