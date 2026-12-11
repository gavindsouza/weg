#!/usr/bin/env bash
# Runs the helper's fd 3 probe through devbox on the host, against a
# throwaway bench whose env/bin/python is the Python of the Frappe major
# under test. devbox is not in the Frappe image, so this half of the probe
# runs here; scripts/real-frappe.sh calls it once per run.
#
# Usage: scripts/real-frappe/fd3-devbox.sh <15|16> [frappe.test]
#
# Without a test binary it builds one, so run it in the dev shell. It
# checks that the probe replies on fd 3 behind devbox, and that a wrapper
# that closes fd 3 makes the helper reply in the file instead. HOME and the
# XDG directories point into a temp dir that is removed on exit; no real
# bench is touched.
set -euo pipefail

usage() {
	sed -n '7,7s/^# \{0,1\}//p' "${BASH_SOURCE[0]}" >&2
	exit 2
}

[[ $# -ge 1 && $# -le 2 ]] || usage
case "$1" in
15) python_attr=python311 ;;
16) python_attr=python314 ;;
*) usage ;;
esac
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

test_binary="${2:-}"
if [[ -z "$test_binary" ]]; then
	(cd "$root" && CGO_ENABLED=0 go test -c -o "$tmp/frappe.test" ./internal/frappe)
	test_binary="$tmp/frappe.test"
fi
test_binary="$(cd "$(dirname "$test_binary")" && pwd)/$(basename "$test_binary")"

python_out="$(nix build --no-link --print-out-paths "nixpkgs#$python_attr")"
bench="$tmp/bench"
mkdir -p "$bench/env/bin" "$bench/sites" "$tmp/home" "$tmp/config" "$tmp/cache" "$tmp/data" "$tmp/state"
printf '{"packages":[]}\n' >"$bench/devbox.json"
printf '#!/bin/sh\nexec %s/bin/python3 "$@"\n' "$python_out" >"$bench/env/bin/python"
chmod 755 "$bench/env/bin/python"

# probe <wrapper> <want>: runs the live probe test and prints its result line.
probe() {
	local out
	if ! out="$(nix shell nixpkgs#devbox -c env \
		HOME="$tmp/home" XDG_CONFIG_HOME="$tmp/config" XDG_CACHE_HOME="$tmp/cache" \
		XDG_DATA_HOME="$tmp/data" XDG_STATE_HOME="$tmp/state" \
		WEG_LIVE_PROBE_BENCH="$bench" WEG_LIVE_PROBE_WRAPPER="$1" WEG_LIVE_PROBE_WANT="$2" \
		"$test_binary" -test.run '^TestProbeLive$' -test.v -test.count=1 2>&1)"; then
		printf '%s\n' "$out" >&2
		echo "FAIL fd3 probe on the host: wrapper $1, want $2" >&2
		return 1
	fi
	grep -q -- '--- PASS: TestProbeLive' <<<"$out" || {
		printf '%s\n' "$out" >&2
		echo "FAIL fd3 probe on the host: wrapper $1 did not run" >&2
		return 1
	}
	printf 'ok   fd3 probe on the host (%s): %s\n' "$python_attr" "$(grep -o 'wrapper [^ ]*: channel .*' <<<"$out")"
}

probe devbox fd3
probe close-fd3 file
