#!/usr/bin/env bash
# Runs weg remote clone and remote pull against a real Frappe site in a
# disposable docker compose project, and checks the exported files and the
# git history they produce.
#
# Usage: scripts/real-frappe.sh <15|16> [weg-binary] [--compare-with <reference-binary>]
#
# Without a binary it builds one with CGO off, so run it in the dev shell:
#   nix develop -c scripts/real-frappe.sh 16
# The binaries run inside the Frappe container, so they must be static.
# With --compare-with, the reference binary clones and pulls the same site
# from the same starting repository after each step, and the two exports
# must hold the same replayed commits, index, working tree and untracked
# files. Git dates are fixed so the reconcile commits can match too.
#
# The project is named wegv2-rf<version>-<random> and has no published
# ports. On exit it is removed with its volumes, and so is every image it
# had to pull; images that were present before are left alone.
set -euo pipefail

usage() {
	sed -n '6,14s/^# \{0,1\}//p' "${BASH_SOURCE[0]}" >&2
	exit 2
}

[[ $# -ge 1 ]] || usage
version="$1"
shift
binary_arg=""
reference_arg=""
while [[ $# -gt 0 ]]; do
	case "$1" in
	--compare-with)
		[[ $# -ge 2 && -z "$reference_arg" ]] || usage
		reference_arg="$2"
		shift 2
		;;
	*)
		[[ -z "$binary_arg" ]] || usage
		binary_arg="$1"
		shift
		;;
	esac
done
case "$version" in
15)
	frappe_image=frappe/erpnext:v15.128.0
	mariadb_image=mariadb:10.6
	;;
16)
	frappe_image=frappe/erpnext:v16.62.0
	mariadb_image=mariadb:11.8
	;;
*) usage ;;
esac
redis_image=redis:6.2-alpine

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# executable <path>: the path made absolute, or exit 2 when it is not an
# executable file.
executable() {
	local path
	path="$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"
	[[ -x "$path" ]] || { echo "real-frappe: $1 is not an executable file" >&2; exit 2; }
	printf '%s' "$path"
}
binary=""
[[ -z "$binary_arg" ]] || binary="$(executable "$binary_arg")"
reference=""
[[ -z "$reference_arg" ]] || reference="$(executable "$reference_arg")"
cd "$root"

compose=scripts/real-frappe/compose.yml
project="wegv2-rf${version}-$(od -An -N4 -tx1 /dev/urandom | tr -d ' \n')"
export FRAPPE_IMAGE="$frappe_image" MARIADB_IMAGE="$mariadb_image"

dc() {
	docker compose -p "$project" -f "$compose" "$@"
}

if docker compose ls -a -q | grep -qx "$project" ||
	[[ -n "$(docker ps -aq --filter "label=com.docker.compose.project=$project")" ]] ||
	[[ -n "$(docker volume ls -q --filter "label=com.docker.compose.project=$project")" ]]; then
	echo "real-frappe: docker compose project $project already exists; refusing to touch it" >&2
	exit 1
fi

missing=()
for image in "$frappe_image" "$mariadb_image" "$redis_image"; do
	docker image inspect "$image" >/dev/null 2>&1 || missing+=("$image")
done

tmp="$(mktemp -d)"
cleaned=""
cleanup() {
	local rc=$?
	[[ -z "$cleaned" ]] || return 0
	cleaned=1
	trap - EXIT INT TERM
	if [[ $rc -ne 0 ]]; then
		echo "real-frappe: failed (exit $rc); last service logs:" >&2
		dc logs --no-color --tail 40 setup backend >&2 || true
	fi
	dc down -v --remove-orphans >&2 || true
	# Remove by tag only: an image that shares its ID with another tag is
	# then just untagged.
	local image
	for image in "${missing[@]}"; do
		docker image rm "$image" >&2 || true
	done
	rm -rf "$tmp"
	exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

if [[ -z "$binary" ]]; then
	CGO_ENABLED=0 go build -o "$tmp/weg" .
	binary="$tmp/weg"
fi

checks=0
pass() {
	checks=$((checks + 1))
	printf 'ok   %s\n' "$*"
}
fail() {
	printf 'FAIL %s\n' "$*" >&2
	exit 1
}
# expect <label> <want> <got>
expect() {
	[[ "$3" == "$2" ]] || fail "$1: want '$2', got '$3'"
	pass "$1: $2"
}

echo "real-frappe: starting $project ($frappe_image, $mariadb_image)" >&2
dc up -d --quiet-pull >&2

# Python is the bench's, so the poll needs nothing the image may lack.
ping='
import sys, time, urllib.request
deadline = time.time() + 180
last = "no answer"
while True:
    try:
        req = urllib.request.Request("http://localhost:8000/api/method/ping", headers={"Host": "localhost"})
        if b"pong" in urllib.request.urlopen(req, timeout=5).read():
            sys.exit(0)
    except Exception as err:
        last = err
    if time.time() > deadline:
        sys.exit(f"site did not answer ping within 180s: {last}")
    time.sleep(2)
'
dc exec -T backend /home/frappe/frappe-bench/env/bin/python -c "$ping"
pass "site answers ping"

if ! git_version="$(dc exec -T backend git --version)"; then
	fail "git is not installed in $frappe_image; weg needs it inside the container"
fi
pass "backend has $git_version"

bench_version="$(dc exec -T backend bench version | awk '$1 == "frappe" { print $2 }')"
[[ -n "$bench_version" ]] || fail "could not read the frappe version from bench version"

dc cp "$binary" backend:/tmp/weg >&2
dc cp scripts/real-frappe/site.py backend:/tmp/site.py >&2
dc exec -T backend mkdir -p /tmp/e2e

# Comparing fixes the dates of commits made now (the reconcile commits);
# replayed commits keep the dates of their Versions.
fixed_dates=()
if [[ -n "$reference" ]]; then
	dc cp "$reference" backend:/tmp/weg-ref >&2
	dc exec -T backend mkdir -p /tmp/e2e/ref
	fixed_dates=(-e GIT_AUTHOR_DATE=2026-01-02T03:04:05+00:00 -e GIT_COMMITTER_DATE=2026-01-02T03:04:05+00:00)
fi

# in_e2e runs a command in the backend as the image user, in /tmp/e2e, with
# a fixed git identity and no global git config.
in_e2e() {
	dc exec -T -w /tmp/e2e \
		-e GIT_CONFIG_GLOBAL=/dev/null \
		-e GIT_AUTHOR_NAME=e2e -e GIT_AUTHOR_EMAIL=e2e@example.invalid \
		-e GIT_COMMITTER_NAME=e2e -e GIT_COMMITTER_EMAIL=e2e@example.invalid \
		"${fixed_dates[@]}" "$@"
}
# in_repo <dir> <command> [args]: like in_e2e, in the repository at dir.
in_repo() {
	local dir="$1"
	shift
	dc exec -T -w "$dir" -e GIT_CONFIG_GLOBAL=/dev/null \
		-e GIT_AUTHOR_NAME=e2e -e GIT_AUTHOR_EMAIL=e2e@example.invalid \
		-e GIT_COMMITTER_NAME=e2e -e GIT_COMMITTER_EMAIL=e2e@example.invalid \
		"${fixed_dates[@]}" backend "$@"
}
in_export() {
	in_repo /tmp/e2e/export "$@"
}
in_ref() {
	in_repo /tmp/e2e/ref/export "$@"
}
# site <token> <command> [args]: runs site.py with that API token.
site() {
	local token="$1"
	shift
	in_e2e -e "WEG_TOKEN=$token" backend /home/frappe/frappe-bench/env/bin/python /tmp/site.py "$@"
}

keys="$(in_e2e backend /home/frappe/frappe-bench/env/bin/python /tmp/site.py setup)"
admin="$(jq -r .admin <<<"$keys")"
dev="$(jq -r .dev <<<"$keys")"
pass "API keys for Administrator and dev@example.com"

# A record is filed under its own module: the Server Script and the Client
# Script on ToDo (a Desk DocType) are both in Custom. Their scripts are in
# sibling files of their JSON, which these checks read.
greet=custom/server_script/weg_greet.py
hello=custom/client_script/weg_hello.js
dev_email=dev@example.com

set_greet() {
	site "$dev" update "Server Script" "Weg Greet" "{\"script\": \"frappe.response['message'] = $1\"}" >/dev/null
}
# commits <range> <path>: author emails of the commits in range touching path.
commits() {
	in_export git log --format=%ae "$1" -- "$2"
}
count() {
	if [[ -z "$1" ]]; then echo 0; else wc -l <<<"$1" | tr -d ' '; fi
}
status() {
	expect "$1: working tree" "$2" "$(in_export git status --porcelain | tr '\n' ' ' | sed 's/ $//')"
}
# same <label> <command> [args]: runs the command in both exports and fails
# unless the outputs are equal. Leaves the output in $same_out.
same_out=""
same() {
	local label="$1" want
	shift
	same_out="$(in_export "$@")" || fail "$label: candidate: $* exited $?"
	want="$(in_ref "$@")" || fail "$label: reference: $* exited $?"
	[[ "$same_out" == "$want" ]] ||
		fail "$label differs (- reference, + candidate):"$'\n'"$(diff <(printf '%s\n' "$want") <(printf '%s\n' "$same_out") || true)"
	pass "$label"
}
# reference_from_candidate: with a reference binary, makes its export a copy
# of the candidate's, so the next pull starts both from the same repository.
reference_from_candidate() {
	[[ -n "$reference" ]] || return 0
	dc exec -T backend sh -c 'rm -rf /tmp/e2e/ref/export && cp -a /tmp/e2e/export /tmp/e2e/ref/export'
}
# reference_pull <label>: with a reference binary, pulls into its export and
# compares the two exports.
reference_pull() {
	[[ -n "$reference" ]] || return 0
	in_ref /tmp/weg-ref remote pull || fail "$1: reference weg remote pull exited $?"
	compare_exports "$1"
}
# compare_exports <label>: the reference export holds what the candidate's
# does. HEAD itself differs: site.toml, which the reconcile commit tracks,
# records the wall-clock cloned_at and last_sync, so the reconcile commit is
# compared field by field and its replayed parent by ID.
tips=""
compare_exports() {
	same "$1: replay tip" git rev-parse HEAD^
	echo "     $1: replay tip $same_out in both"
	tips+=", $1 $same_out"
	same "$1: reconcile commit without its tree" sh -c 'git cat-file commit HEAD | sed "/^tree /d"'
	same "$1: index outside .weg/site.toml" git ls-files -s -- . ':(exclude).weg/site.toml'
	same "$1: .weg/site.toml without cloned_at and last_sync" \
		sed -E '/^[[:space:]]*(cloned_at|last_sync)[[:space:]]*=/d' .weg/site.toml
	same "$1: git status" git status --porcelain
	same "$1: untracked and ignored files" sh -c \
		'git ls-files -o -z -- . ":(exclude).weg/last_push_commit" ":(exclude).weg/tmp" | sort -z | xargs -0r sha256sum'
	echo "     $1: HEAD $(in_export git rev-parse HEAD) (candidate), $(in_ref git rev-parse HEAD) (reference);" \
		"they differ only through cloned_at and last_sync"
}
greet_holds() {
	if in_export grep -qF "frappe.response['message'] = $2" "$greet"; then
		pass "$1: $greet holds = $2"
	else
		fail "$1: $greet does not hold = $2: $(in_export cat "$greet" || true)"
	fi
}

# Clone: a Server Script inserted and edited once before the clone. v15 and
# v16 write no Version on insert, so the history holds the edit only.
site "$dev" insert "Server Script" '{"name": "Weg Greet", "script_type": "API", "api_method": "weg_greet", "module": "Custom", "script": "frappe.response['"'"'message'"'"'] = 1"}' >/dev/null
set_greet 2
expect "site holds one Version for Weg Greet" 1 "$(site "$dev" versions "Server Script" "Weg Greet")"

in_e2e backend /tmp/weg remote clone http://localhost:8000 export \
	--api-key "${admin%%:*}" --api-secret "${admin#*:}" --non-interactive ||
	fail "clone: weg remote clone exited $?"
pass "clone: exit 0"
greet_holds clone 2
in_export test -f .weg/site.toml || fail "clone: .weg/site.toml is missing"
pass "clone: .weg/site.toml exists"
# The clone writes the workspace's .gitignore and .pre-commit-config.yaml
# after it checks out the site branch, and a pull's reconcile commit holds
# only the site's state, so they stay untracked. Pinned here so a change to
# it is noticed.
workspace_files="?? .gitignore ?? .pre-commit-config.yaml"
status clone "$workspace_files"
# The clone starts the document from the replayed state, not from its
# creation: one commit for the edit, by its author.
clone_commits="$(commits HEAD "$greet")"
expect "clone: commits touching $greet" 1 "$(count "$clone_commits")"
expect "clone: author of the $greet commit" "$dev_email" "$clone_commits"
head="$(in_export git rev-parse HEAD)"
if [[ -n "$reference" ]]; then
	# The export's directory name becomes the site name in site.toml.
	in_repo /tmp/e2e/ref /tmp/weg-ref remote clone http://localhost:8000 export \
		--api-key "${admin%%:*}" --api-secret "${admin#*:}" --non-interactive ||
		fail "clone: reference weg remote clone exited $?"
	compare_exports clone
fi

# First pull: one edit.
sleep 1
set_greet 3
reference_from_candidate
in_export /tmp/weg remote pull || fail "pull 1: weg remote pull exited $?"
pass "pull 1: exit 0"
greet_holds "pull 1" 3
pulled="$(commits "$head..HEAD" "$greet")"
expect "pull 1: new commits touching $greet" 1 "$(count "$pulled")"
expect "pull 1: author of the $greet commit" "$dev_email" "$pulled"
status "pull 1" "$workspace_files"
head="$(in_export git rev-parse HEAD)"
reference_pull "pull 1"

# Second pull: two edits and a new Client Script.
sleep 1
set_greet 4
set_greet 5
site "$dev" insert "Client Script" '{"name": "Weg Hello", "dt": "ToDo", "view": "Form", "enabled": 1, "module": "Custom", "script": "// hello"}' >/dev/null
reference_from_candidate
in_export /tmp/weg remote pull || fail "pull 2: weg remote pull exited $?"
pass "pull 2: exit 0"
greet_holds "pull 2" 5
pulled="$(commits "$head..HEAD" "$greet")"
expect "pull 2: new commits touching $greet" 2 "$(count "$pulled")"
expect "pull 2: authors of the $greet commits" "$dev_email $dev_email" "$(tr '\n' ' ' <<<"$pulled" | sed 's/ $//')"
added="$(in_export git log --diff-filter=A --format=%ae HEAD -- "$hello")"
expect "pull 2: commits adding $hello" 1 "$(count "$added")"
in_export grep -qF '// hello' "$hello" || fail "pull 2: $hello does not hold the script"
pass "pull 2: $hello holds the script"
status "pull 2" "$workspace_files"
reference_pull "pull 2"

summary="$checks checks"
[[ -z "$reference" ]] || summary+="; replay tips equal: ${tips#, }"
echo "real-frappe v$version (frappe $bench_version): PASS ($summary)"
