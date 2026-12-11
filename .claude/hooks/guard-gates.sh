#!/usr/bin/env bash
# Keeps legacy.txt and acceptance/testdata/xfail.txt shrink-only.
#
# Before an Edit, Write or MultiEdit of either list: build the proposed
# content, run `scripts/legacy.sh shrink-only <current> <proposed>` (the
# comparison scripts/gate-compare.sh runs for both lists) and deny with
# exit 2 when the edit adds an entry or raises a phase.
#
# With --after (PostToolUse for Bash): compare the working-tree lists with
# HEAD's and exit 2, asking for a revert, when either grew. A Bash command
# cannot be judged before it runs, which is why this check runs after it.
set -euo pipefail

root="${CLAUDE_PROJECT_DIR:-$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)}"
lists=(legacy.txt acceptance/testdata/xfail.txt)

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# shrink_only <current> <proposed> <label> exits 2 with the reasons when
# the proposed list adds or loosens an entry.
shrink_only() {
	local out
	if ! out="$("$root/scripts/legacy.sh" shrink-only "$1" "$2" 2>&1)"; then
		printf '%s may only shrink:\n%s\n' "$3" "$out" >&2
		return 1
	fi
}

if [[ "${1:-}" == --after ]]; then
	cat >/dev/null
	bad=0
	for rel in "${lists[@]}"; do
		git -C "$root" cat-file -e "HEAD:$rel" 2>/dev/null || continue
		[[ -f "$root/$rel" ]] || continue
		git -C "$root" show "HEAD:$rel" >"$tmp/head"
		shrink_only "$tmp/head" "$root/$rel" "$rel" || bad=1
	done
	if ((bad)); then
		echo 'Revert the change: these lists only shrink.' >&2
		exit 2
	fi
	exit 0
fi

input="$(cat)"
file="$(jq -r '.tool_input.file_path // ""' <<<"$input" 2>/dev/null || true)"
rel=""
for l in "${lists[@]}"; do
	if [[ "$file" == "$root/$l" || "$file" == "$l" ]]; then
		rel="$l"
	fi
done
[[ -n "$rel" ]] || exit 0

current="$root/$rel"
[[ -f "$current" ]] || : >"$tmp/empty"
[[ -f "$current" ]] || current="$tmp/empty"

# Content is read with a trailing sentinel so $(...) keeps final newlines.
# apply <old> <new> <all> rewrites $content in place.
apply() {
	if [[ "$3" == true ]]; then
		content="${content//"$1"/"$2"}"
	else
		content="${content/"$1"/"$2"}"
	fi
}

case "$(jq -r '.tool_name // ""' <<<"$input" 2>/dev/null || true)" in
Write)
	jq -j '.tool_input.content // ""' <<<"$input" >"$tmp/new"
	;;
Edit | MultiEdit)
	content="$(cat "$current"; printf x)"
	content="${content%x}"
	while IFS= read -r edit; do
		old="$(jq -j '.old_string // "" | . + "x"' <<<"$edit")"
		new="$(jq -j '.new_string // "" | . + "x"' <<<"$edit")"
		all="$(jq -r '.replace_all // false' <<<"$edit")"
		[[ -n "${old%x}" ]] || continue
		apply "${old%x}" "${new%x}" "$all"
	done < <(jq -c '(.tool_input.edits // [.tool_input])[]' <<<"$input")
	printf '%s' "$content" >"$tmp/new"
	;;
*)
	exit 0
	;;
esac

shrink_only "$current" "$tmp/new" "$rel" || exit 2
