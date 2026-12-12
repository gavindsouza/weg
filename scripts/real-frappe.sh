#!/usr/bin/env bash
# Runs weg remote clone, remote pull and remote push against a real Frappe
# site in a disposable docker compose project, and checks the exported files,
# the git history they produce and what the site holds after a push.
#
# Usage: scripts/real-frappe.sh <15|16> [weg-binary] [--compare-with <reference-binary>]
#
# Without a binary it builds one with CGO off, so run it in the dev shell:
#   nix develop -c scripts/real-frappe.sh 16
# The binaries run inside the container, so they must be static.
# With --compare-with, the reference binary clones and pulls the same site
# from the same starting repository after each step, and the two exports
# must hold the same replayed commits, index, working tree and untracked
# files. Git dates are fixed so the reconcile commits can match too.
#
# It checks, on both versions: whole-document commits in a clone (including a
# Client Script deleted before it), the site branch at HEAD and no retired
# .weg/last_push_commit after the clone and every pull, a clean tree after
# each, sibling files,
# Text, JSON and HTML Editor edits replayed with their newlines, the module
# scope, and the exit 3 of a pull that would overwrite an uncommitted edit.
# On v16 from 16.60.0 it also checks that the four Flow types export with
# replayed history and that the live Flow field lists equal the fixture
# internal/remote/site/testdata/flow_fields.json; on v15 that none of them
# is exported or mentioned on stderr.
#
# Then it pushes: a committed sibling-file edit reaches the site and a later
# site edit pulls back with the site branch and HEAD agreeing; a push over a
# site edit made since the last pull exits 3 and leaves the site's modified
# and script as they were; a deletion off a terminal without --allow-delete
# exits 3 and the document stays. With Flow, an Agent linking a Tool nobody
# has exits 3 naming it with nothing created, and with the Tool and a Trigger
# added the site creates the Tool, then the Agent, then the Trigger.
#
# Last, the shell access (scripts/real-frappe/shell.sh): the helper's pytest
# suite with its live tests against the site; doc new, get, set, list and
# delete (refused with exit 3 off a terminal without --allow-delete), call
# (frappe.ping, and PermissionError for a method that is not whitelisted),
# db query (an UPDATE refused with exit 3 and nothing changed, then run with
# --write), py with -c, a file and stdin, the bench passthrough and exec,
# each with data alone on stdout; the helper's fd 3 probe with no wrapper
# and behind uv in the container and behind devbox on the host
# (scripts/real-frappe/fd3-devbox.sh), and a wrapper that closes fd 3 or
# replaces it, where the reply must come in the reply file. It prints the
# HTTP status of the REST v2 document and meta endpoints without judging
# them.
#
# The site is made the way a user makes one: a bare debian:bookworm-slim
# container (scripts/real-frappe/compose.yml) gets git, curl and the Nix
# installer's prerequisites, Nix from its official installer and devbox and
# uv from weg self install-tools, and weg new writes a bench whose frappe is
# cloned at a pinned tag: v15.130.0 or v16.63.1, the frappe the
# frappe/erpnext:v15.128.0 and v16.62.0 images carried, which the Flow field
# fixture and the replay checks were written against. weg sync builds it and
# weg start runs its web server.
#
# The project is named wegv2-rf<version>-<random> and has no published
# ports. On exit it is removed with its volumes, and so is the base image
# when the run pulled it; images that were present before are left alone.
# The run does not start when /home has less than 12 GB free, and it kills
# its container and stops when /home falls under 6 GB while it runs.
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
15) frappe_tag=v15.130.0 ;;
16) frappe_tag=v16.63.1 ;;
*) usage ;;
esac
base_image=debian:bookworm-slim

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
min_free_kb=$((12 * 1024 * 1024))
floor_kb=$((6 * 1024 * 1024))

# shellcheck source=scripts/real-frappe/dc.sh
source scripts/real-frappe/dc.sh

free_kb() {
	df -Pk /home | awk 'NR == 2 { print $4 }'
}

if [[ "$(free_kb)" -lt "$min_free_kb" ]]; then
	echo "real-frappe: /home has $(df -Ph /home | awk 'NR == 2 { print $4 }') free, under 12 GB; not starting" >&2
	exit 1
fi

if docker compose ls -a -q | grep -qx "$project" ||
	[[ -n "$(docker ps -aq --filter "label=com.docker.compose.project=$project")" ]] ||
	[[ -n "$(docker volume ls -q --filter "label=com.docker.compose.project=$project")" ]]; then
	echo "real-frappe: docker compose project $project already exists; refusing to touch it" >&2
	exit 1
fi

missing=()
docker image inspect "$base_image" >/dev/null 2>&1 || missing+=("$base_image")

tmp="$(mktemp -d)"
cleaned=""
watcher=""
cleanup() {
	local rc=$?
	[[ -z "$cleaned" ]] || return 0
	cleaned=1
	trap - EXIT INT TERM
	[[ -z "$watcher" ]] || kill "$watcher" 2>/dev/null || true
	[[ $rc -eq 0 ]] || echo "real-frappe: failed (exit $rc)" >&2
	# A passing run ends with its PASS line, so its clean-up is quiet.
	# Output goes to descriptor 2 itself: reopening /dev/stderr would
	# truncate a log file that stderr points at.
	local quiet=2
	[[ $rc -ne 0 ]] || exec {quiet}>/dev/null
	dc down -v --remove-orphans >&"$quiet" 2>&1 || true
	# Remove by tag only: an image that shares its ID with another tag is
	# then just untagged.
	local image
	for image in "${missing[@]}"; do
		docker image rm "$image" >&"$quiet" 2>&1 || true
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

started=$SECONDS
echo "real-frappe: starting $project ($base_image, frappe $frappe_tag) with $(df -Ph /home | awk 'NR == 2 { print $4 }') free on /home" >&2
dc up -d --quiet-pull >&2

# watch_disk records the least free space on /home in $tmp/lowest and,
# should it fall under the floor, kills this run's container, which ends
# whatever runs in it, and stops the run.
lowest="$tmp/lowest"
free_kb >"$lowest"
watch_disk() {
	local now low=0
	while sleep 10; do
		now="$(free_kb)"
		[[ "$now" =~ ^[0-9]+$ ]] || continue
		[[ "$now" -ge "$(cat "$lowest")" ]] || echo "$now" >"$lowest"
		if [[ "$now" -ge "$floor_kb" ]]; then
			low=0
			continue
		fi
		low=$((low + 1))
		if [[ $low -ge 2 ]]; then
			echo "real-frappe: /home has ${now} KB free, under 6 GB; killing $project" >&2
			dc kill >/dev/null 2>&1 || true
			kill -TERM "$1" 2>/dev/null || true
			return
		fi
	done
}
watch_disk $$ &
watcher=$!

# The machine, as root: what docs/getting-started.md says a user must have,
# the user weg with the uid compose.yml runs as, and /nix made the user's,
# the one step of the single-user Nix installer that needs root. sandbox =
# false is for the container alone: Nix's build sandbox needs user
# namespaces that docker does not grant. The home and its cache are mount
# points, which docker makes root's. jq is for the checks, which read the
# export's JSON inside the container.
dc exec -T -u root -e PATH=/usr/sbin:/usr/bin:/sbin:/bin backend bash -euo pipefail -c '
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq --no-install-recommends ca-certificates curl git xz-utils jq >/dev/null
useradd -M -u 1000 -d /home/weg -s /bin/bash weg
chown weg:weg /home/weg /home/weg/.cache
mkdir -p -m 0755 /nix && chown weg /nix
install -d -o weg -g weg /home/weg/.config /home/weg/.config/nix
printf "%s\n" "sandbox = false" >/home/weg/.config/nix/nix.conf
chown weg:weg /home/weg/.config/nix/nix.conf
' >&2
dc cp "$binary" backend:/tmp/weg >&2
dc exec -T -u root -e PATH=/usr/sbin:/usr/bin:/sbin:/bin backend chmod 755 /tmp/weg

# The site, as the user: Nix from its official installer, devbox and uv
# from weg, and a bench whose frappe is the pinned tag, checked out as the
# version branch weg.toml names so sync keeps it. Developer mode is off, as
# on a production site. Only web starts, with MariaDB and Redis, as on the
# frappe_docker backend the checks were written against: a worker would run
# the job Frappe enqueues on delete, which removes the deleted document's
# Versions, and the clone checks replay a deleted Client Script's edit.
bench_dir=/home/weg/rf
build_log="$tmp/build.log"
# shellcheck disable=SC2016 # the container's shell expands these
dc exec -T -w /home/weg -e GIT_CONFIG_GLOBAL=/dev/null backend bash -euo pipefail -c '
version="$1" tag="$2" bench="$3"
bash -c "sh <(curl --proto =https --tlsv1.2 -sSfL https://nixos.org/nix/install) --no-daemon" </dev/null >/tmp/nix-install.log 2>&1 ||
	{ tail -n 30 /tmp/nix-install.log; exit 1; }
/tmp/weg self install-tools </dev/null
/tmp/weg new "$(basename "$bench")" --bench --frappe "$version" --site localhost --no-sync </dev/null
printf "%s\n" "" "[services.web]" "developer_mode = false" >>"$bench/weg.toml"
git clone -q --depth 1 --branch "$tag" https://github.com/frappe/frappe "$bench/apps/frappe" 2>&1
git -C "$bench/apps/frappe" switch -q -c "version-$version"
cd "$bench"
/tmp/weg sync </dev/null
/tmp/weg bench set-config -gp server_script_enabled 1 </dev/null
/tmp/weg bench --site localhost execute frappe.db.set_single_value \
	--args "[\"System Settings\", \"time_zone\", \"Asia/Kolkata\"]" </dev/null
/tmp/weg start web </dev/null
' sh "$version" "$frappe_tag" "$bench_dir" >"$build_log" 2>&1 ||
	fail "site: the weg-built bench failed:"$'\n'"$(tail -n 60 "$build_log")"
echo "     site: built and started by weg in $((SECONDS - started))s" >&2

# Python is the bench's, so the poll needs nothing the machine lacks.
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
dc exec -T backend "$bench_dir/env/bin/python" -c "$ping"
pass "site answers ping"

bench_version="$(dc exec -T -w "$bench_dir" backend /tmp/weg bench version | awk '$1 == "frappe" { print $2 }')"
[[ -n "$bench_version" ]] || fail "could not read the frappe version from bench version"
expect "site: frappe is the pinned tag" "${frappe_tag#v}" "$bench_version"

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

# in_e2e runs a command in the backend as the user weg, in /tmp/e2e, with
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
	in_e2e -e "WEG_TOKEN=$token" backend "$bench_dir/env/bin/python" /tmp/site.py "$@"
}

keys="$(in_e2e backend "$bench_dir/env/bin/python" /tmp/site.py setup)"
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

# Flow exists from Frappe 16.60.0 (ADR 0013); v15 and earlier v16 have none.
flow=""
if [[ "$(printf '%s\n16.60.0\n' "$bench_version" | sort -V | head -n1)" == "16.60.0" ]]; then
	flow=1
fi
# Everything weg writes to stderr in a clone or pull, so a v15 run can be
# checked for Flow noise.
errlog="$tmp/weg.stderr"
: >"$errlog"
site_branch() {
	local head
	head="$(in_export git rev-parse HEAD)"
	expect "$1: weg/site/export is HEAD" "$head" "$(in_export git rev-parse weg/site/export)"
	if in_export test -e .weg/last_push_commit; then
		fail "$1: .weg/last_push_commit exists; the site branch replaced it"
	fi
	pass "$1: no .weg/last_push_commit"
}
# bytes <label> <want-printf-format> <got-command...>: the output of the
# command in the export and the printf'd bytes are the same bytes.
bytes() {
	local label="$1" want="$2" got
	shift 2
	got="$(in_export "$@" | od -An -tx1 | tr -s ' \n' ' ')" || fail "$label: $* exited $?"
	[[ "$got" == "$(printf '%b' "$want" | od -An -tx1 | tr -s ' \n' ' ')" ]] ||
		fail "$label: bytes differ: want $(printf '%b' "$want" | od -An -c | tr -s ' ' | head -c 300), got $(in_export "$@" | od -An -c | tr -s ' ' | head -c 300)"
	pass "$label: byte for byte"
}
# field_at <commit> <path> <jq filter>: a field of the JSON file at commit,
# raw and without a trailing newline added.
field_at() {
	in_export sh -c "git show '$1:$2' | jq -j '$3'"
}
# intermediate <label> <path>: the commit before the newest touching path.
intermediate() {
	in_export git log --format=%H -- "$2" | sed -n 2p
}

greet_json=custom/server_script/weg_greet.json
gone=custom/client_script/weg_gone.json
note=desk/custom_field/todo.json
report=custom/report/weg_report/weg_report.json
head_json=custom/letter_head/weg_head.json
flow_files=(
	flow/flow_tool/weg_tool.json
	flow/flow_agent/weg_agent.json
	flow/flow_trigger/weg_trigger.json
	flow/flow_skill/weg_skill.json
)

# Before the clone: a Server Script inserted and edited once, a Client Script
# inserted, edited and deleted, and the records the later checks edit. v15 and
# v16 write no Version on insert, so the history holds the edits only.
site "$dev" insert "Server Script" '{"name": "Weg Greet", "script_type": "API", "api_method": "weg_greet", "module": "Custom", "script": "frappe.response['"'"'message'"'"'] = 1"}' >/dev/null
set_greet 2
expect "site holds one Version for Weg Greet" 1 "$(site "$dev" versions "Server Script" "Weg Greet")"
site "$dev" insert "Client Script" '{"name": "Weg Gone", "dt": "ToDo", "view": "Form", "enabled": 1, "module": "Custom", "script": "// one"}' >/dev/null
site "$dev" update "Client Script" "Weg Gone" '{"script": "// two"}' >/dev/null
expect "site holds one Version for Weg Gone" 1 "$(site "$dev" versions "Client Script" "Weg Gone")"
site "$dev" delete "Client Script" "Weg Gone" >/dev/null
site "$dev" insert "Server Script" '{"name": "Weg Desk", "script_type": "API", "api_method": "weg_desk", "module": "Desk", "script": "frappe.response['"'"'message'"'"'] = 0"}' >/dev/null
site "$dev" insert "Custom Field" '{"dt": "ToDo", "fieldname": "weg_note", "label": "Weg Note", "fieldtype": "Data", "insert_after": "description", "description": "first"}' >/dev/null
site "$dev" insert "Report" '{"report_name": "Weg Report", "ref_doctype": "ToDo", "report_type": "Report Builder", "is_standard": "No", "module": "Custom", "json": "{\"filters\": []}"}' >/dev/null
site "$dev" insert "Letter Head" '{"letter_head_name": "Weg Head", "source": "HTML", "content": "<div>first</div>"}' >/dev/null
pass "site holds the pre-clone records"

if [[ -n "$flow" ]]; then
	site "$dev" insert "Flow Provider" '{"provider": "openai", "api_key": "sk-weg-fake-provider-key"}' >/dev/null
	site "$dev" insert "Flow Model" '{"title": "Weg Model", "provider": "openai", "model_id": "gpt-4o-mini", "api_key": "sk-weg-fake-model-key"}' >/dev/null
	site "$dev" insert "Flow Tool" '{"title": "Weg Tool", "slug": "weg_tool", "type": "Script", "enabled": 1, "description": "Returns a number.", "code": "def main():\n    return 1\n"}' >/dev/null
	site "$dev" insert "Flow Skill" '{"title": "Weg Skill", "enabled": 1, "description": "A skill.", "instructions": "Answer in one line."}' >/dev/null
	site "$dev" insert "Flow Agent" '{"title": "Weg Agent", "enabled": 1, "description": "Answers briefly.", "model": "Weg Model", "tools": [{"tool": "weg_tool"}], "instructions": "Be brief.\nUse one line."}' >/dev/null
	site "$dev" insert "Flow Trigger" '{"title": "Weg Trigger", "agent": "Weg Agent", "enabled": 0, "target_doctype": "ToDo", "doc_event": "after_insert", "condition": "doc.status == \"Open\"\n", "prompt_template": "Summarise {{ doc.name }}\n"}' >/dev/null
	site "$dev" update "Flow Tool" weg_tool '{"code": "def main():\n    return 2\n"}' >/dev/null
	site "$dev" update "Flow Skill" "Weg Skill" '{"instructions": "Answer in two lines.\nBe plain."}' >/dev/null
	site "$dev" update "Flow Agent" "Weg Agent" '{"instructions": "Be brief.\nUse two lines."}' >/dev/null
	site "$dev" update "Flow Trigger" "Weg Trigger" '{"condition": "doc.status == \"Closed\"\n", "prompt_template": "Summarise {{ doc.name }} again\n"}' >/dev/null
	pass "site holds the Flow records, each edited once"
fi

in_e2e backend /tmp/weg remote clone http://localhost:8000 export \
	--api-key "${admin%%:*}" --api-secret "${admin#*:}" --non-interactive 2>>"$errlog" ||
	fail "clone: weg remote clone exited $?"
pass "clone: exit 0"
greet_holds clone 2
in_export test -f .weg/site.toml || fail "clone: .weg/site.toml is missing"
pass "clone: .weg/site.toml exists"
# A clone commits everything it writes, .gitignore and the pre-commit config
# included: the tree is clean.
status clone ""
site_branch clone

# Every commit holds a whole document. Weg Greet was created, then edited:
# two commits, both by its author, each with all of HEAD's keys.
greet_commits="$(in_export git log --format=%H -- "$greet_json")"
expect "clone: commits touching $greet_json" 2 "$(count "$greet_commits")"
expect "clone: authors of the $greet_json commits" "$dev_email" "$(in_export git log --format=%ae -- "$greet_json" | sort -u)"
expect "clone: commits touching $greet" 2 "$(count "$(commits HEAD "$greet")")"
head_keys="$(in_export jq -c 'keys' "$greet_json")"
for c in $greet_commits; do
	expect "clone: keys of $greet_json at ${c:0:10}" "$head_keys" "$(in_export sh -c "git show '$c:$greet_json' | jq -c keys")"
done
expect "clone: $greet_json has no script key" false "$(in_export jq 'has("script")' "$greet_json")"
# Weg Gone was deleted before the clone: created, edited, deleted, absent at
# HEAD. Its edit changed only the script, which lives in the sibling .js, so
# the JSON has a create and a delete commit and the .js has all three. Even
# the create commit holds the whole document: its JSON has the keys of the
# last one, and its script is the original, not the edited one.
gone_js="${gone%.json}.js"
expect "clone: history of $gone_js" "A M D" "$(in_export git log --reverse --format= --name-status -- "$gone_js" | cut -f1 | tr '\n' ' ' | sed 's/ $//')"
expect "clone: history of $gone" "A D" "$(in_export git log --reverse --format= --name-status -- "$gone" | cut -f1 | tr '\n' ' ' | sed 's/ $//')"
in_export test ! -e "$gone" || fail "clone: $gone is present at HEAD"
pass "clone: $gone is absent at HEAD"
gone_commits="$(in_export git log --reverse --format=%H -- "$gone_js")"
create_gone="$(sed -n 1p <<<"$gone_commits")"
edit_gone="$(sed -n 2p <<<"$gone_commits")"
delete_gone="$(sed -n 3p <<<"$gone_commits")"
expect "clone: Weg Gone create commit holds the keys of the last version" \
	"$(in_export sh -c "git show '$delete_gone^:$gone' | jq -c keys")" "$(in_export sh -c "git show '$create_gone:$gone' | jq -c keys")"
expect "clone: Weg Gone create commit has no script key" false "$(in_export sh -c "git show '$create_gone:$gone' | jq 'has(\"script\")'")"
bytes "clone: Weg Gone script in its create commit" '// one' git show "$create_gone:$gone_js"
bytes "clone: Weg Gone script in its edit commit" '// two' git show "$edit_gone:$gone_js"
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
in_export /tmp/weg remote pull 2>>"$errlog" || fail "pull 1: weg remote pull exited $?"
pass "pull 1: exit 0"
greet_holds "pull 1" 3
pulled="$(commits "$head..HEAD" "$greet")"
expect "pull 1: new commits touching $greet" 1 "$(count "$pulled")"
expect "pull 1: author of the $greet commit" "$dev_email" "$pulled"
status "pull 1" ""
site_branch "pull 1"
head="$(in_export git rev-parse HEAD)"
reference_pull "pull 1"

# Second pull: two edits and a new Client Script on ToDo, which is filed
# under its own module, Custom, and not under ToDo's.
sleep 1
set_greet 4
set_greet 5
site "$dev" insert "Client Script" '{"name": "Weg Hello", "dt": "ToDo", "view": "Form", "enabled": 1, "module": "Custom", "script": "// hello"}' >/dev/null
reference_from_candidate
in_export /tmp/weg remote pull 2>>"$errlog" || fail "pull 2: weg remote pull exited $?"
pass "pull 2: exit 0"
greet_holds "pull 2" 5
pulled="$(commits "$head..HEAD" "$greet")"
expect "pull 2: new commits touching $greet" 2 "$(count "$pulled")"
expect "pull 2: authors of the $greet commits" "$dev_email $dev_email" "$(tr '\n' ' ' <<<"$pulled" | sed 's/ $//')"
added="$(in_export git log --diff-filter=A --format=%ae HEAD -- "$hello")"
expect "pull 2: commits adding $hello" 1 "$(count "$added")"
in_export grep -qF '// hello' "$hello" || fail "pull 2: $hello does not hold the script"
pass "pull 2: $hello holds the script"
expect "pull 2: files under desk/client_script" "" "$(in_export git ls-files desk/client_script | tr '\n' ' ')"
status "pull 2" ""
site_branch "pull 2"
head="$(in_export git rev-parse HEAD)"
reference_pull "pull 2"

# Third pull: Text, Code (JSON) and HTML Editor fields edited twice, so that
# the replay has an intermediate state to hold their newlines.
sleep 1
site "$dev" update "Custom Field" "ToDo-weg_note" '{"description": "line one\nline two"}' >/dev/null
site "$dev" update "Custom Field" "ToDo-weg_note" '{"description": "final"}' >/dev/null
site "$dev" update "Report" "Weg Report" '{"json": "{\n  \"filters\": [],\n  \"columns\": [1]\n}"}' >/dev/null
site "$dev" update "Report" "Weg Report" '{"json": "{\"filters\": [], \"columns\": [2]}"}' >/dev/null
site "$dev" update "Letter Head" "Weg Head" '{"content": "<div>one</div>\n<div>two</div>\n"}' >/dev/null
site "$dev" update "Letter Head" "Weg Head" '{"content": "<div>three</div>"}' >/dev/null
in_export /tmp/weg remote pull 2>>"$errlog" || fail "pull 3: weg remote pull exited $?"
pass "pull 3: exit 0"
status "pull 3" ""
site_branch "pull 3"
mid="$(intermediate "pull 3" "$note")"
[[ -n "$mid" ]] || fail "pull 3: $note has no intermediate commit"
bytes "pull 3: Custom Field description (Text) in the intermediate commit" 'line one\nline two' \
	sh -c "git show '$mid:$note' | jq -j '.. | objects | select(.fieldname? == \"weg_note\") | .description'"
mid="$(intermediate "pull 3" "$report")"
[[ -n "$mid" ]] || fail "pull 3: $report has no intermediate commit"
bytes "pull 3: Report json (Code, JSON) in the intermediate commit" '{\n  "filters": [],\n  "columns": [1]\n}' \
	sh -c "git show '$mid:$report' | jq -j '.json'"
mid="$(intermediate "pull 3" "$head_json")"
[[ -n "$mid" ]] || fail "pull 3: $head_json has no intermediate commit"
bytes "pull 3: Letter Head content (HTML Editor) in the intermediate commit" '<div>one</div>\n<div>two</div>\n' \
	sh -c "git show '$mid:$head_json' | jq -j '.content'"
head="$(in_export git rev-parse HEAD)"

# Scope: Weg Desk is in the Desk module. A clone scoped to Custom holds
# neither it nor anything else under desk/; a module that does not exist
# is a usage error.
in_e2e backend /tmp/weg remote clone http://localhost:8000 export-scoped --modules Custom \
	--api-key "${admin%%:*}" --api-secret "${admin#*:}" --non-interactive 2>>"$errlog" ||
	fail "scope: weg remote clone --modules Custom exited $?"
expect "scope: files under desk/ in the Custom clone" "" "$(in_repo /tmp/e2e/export-scoped git ls-files desk | tr '\n' ' ')"
in_repo /tmp/e2e/export-scoped test -f "custom/server_script/weg_greet.json" || fail "scope: the Custom clone has no weg_greet.json"
pass "scope: the Custom clone holds weg_greet"
in_repo /tmp/e2e/export test -f desk/server_script/weg_desk.json || fail "scope: the full clone has no weg_desk.json"
pass "scope: the full clone holds weg_desk"
rc=0
in_e2e backend /tmp/weg remote clone http://localhost:8000 export-nope --modules Nope \
	--api-key "${admin%%:*}" --api-secret "${admin#*:}" --non-interactive 2>"$tmp/nope.err" || rc=$?
expect "scope: --modules Nope exits" 2 "$rc"
echo "     scope: weg said: $(head -n 3 "$tmp/nope.err" | tr '\n' ' ')"
in_e2e backend test ! -e export-nope || fail "scope: --modules Nope left a directory behind"

# Flow: v16 from 16.60.0 exports the four types with replayed history; v15
# and earlier v16 do not have them and say nothing about it.
if [[ -n "$flow" ]]; then
	echo "     flow: bench version reports frappe $bench_version (16.60.0 or later)"
	for f in "${flow_files[@]}"; do
		in_export test -f "$f" || fail "flow: $f is missing"
		expect "flow: commits touching $f" 2 "$(count "$(in_export git log --format=%H -- "$f")")"
		expect "flow: authors of the $f commits" "$dev_email" "$(in_export git log --format=%ae -- "$f" | sort -u)"
		echo "     flow: $f: $(in_export git log --reverse --format='%h %ae %s' -- "$f" | tr '\n' ';')"
	done
	in_export test -f flow/flow_tool/weg_tool.py || fail "flow: weg_tool.py is missing"
	bytes "flow: weg_tool.py" 'def main():\n    return 2\n' cat flow/flow_tool/weg_tool.py
	bytes "flow: weg_agent.instructions.jinja" 'Be brief.\nUse two lines.' cat flow/flow_agent/weg_agent.instructions.jinja
	in_export test -f flow/flow_trigger/weg_trigger.condition.py || fail "flow: the Trigger condition file is missing"
	in_export test -f flow/flow_trigger/weg_trigger.prompt.jinja || fail "flow: the Trigger prompt file is missing"
	bytes "flow: weg_skill.instructions.jinja" 'Answer in two lines.\nBe plain.' cat flow/flow_skill/weg_skill.instructions.jinja
	in_export test -f flow/flow_skill/weg_skill.json || fail "flow: the Skill JSON is missing"
	# The first commit of each is the document as it was created.
	first="$(in_export git log --reverse --format=%H -- flow/flow_tool/weg_tool.py | sed -n 1p)"
	bytes "flow: weg_tool.py in its create commit" 'def main():\n    return 1\n' git show "$first:flow/flow_tool/weg_tool.py"
	expect "flow: files filed from the frappe app" 0 "$(in_export git ls-files flow | grep -c '/frappe' || true)"
	# .weg/site.toml names the auth method api_key; that is no secret.
	expect "flow: api_key in the tree outside .weg/site.toml" "" "$(in_export git grep -n api_key -- . ':(exclude).weg/site.toml' || true)"
	expect "flow: api_key in any commit outside .weg/site.toml" "" "$(in_export git log --all --format=%H -S api_key -- . ':(exclude).weg/site.toml')"
	expect "flow: the fake keys in any commit" "" "$(in_export git log --all --format=%H -S sk-weg-fake)"
	expect "flow: weg_tool.json has no code key" false "$(in_export jq 'has("code")' flow/flow_tool/weg_tool.json)"

	# The live field lists of the four doctypes and their child tables are
	# the ones the fixture holds: a field Frappe added or changed fails here.
	fixture=internal/remote/site/testdata/flow_fields.json
	mapfile -t flow_doctypes < <(jq -r '.doctypes | keys[]' "$fixture")
	live="$(site "$admin" meta "${flow_doctypes[@]}")"
	# shellcheck disable=SC2016 # jq variables, not shell ones
	fields='to_entries[] | .key as $d | .value[] | "\($d): \(.fieldname) (\(.fieldtype))"'
	want="$(jq -r ".doctypes | $fields" "$fixture" | sort)"
	got="$(jq -r "$fields" <<<"$live" | sort)"
	only_fixture="$(comm -23 <(printf '%s\n' "$want") <(printf '%s\n' "$got"))"
	only_live="$(comm -13 <(printf '%s\n' "$want") <(printf '%s\n' "$got"))"
	if [[ -n "$only_fixture$only_live" ]]; then
		fail "flow: live meta of Frappe $bench_version differs from $fixture (Frappe $(jq -r .frappe "$fixture"))"$'\n'"in the fixture only:"$'\n'"$only_fixture"$'\n'"on the site only:"$'\n'"$only_live"
	fi
	pass "flow: live meta of ${#flow_doctypes[@]} doctypes equals $fixture ($(jq -r .frappe "$fixture"))"
else
	in_export test ! -e flow || fail "flow: v$version has a flow/ directory"
	expect "flow: files under flow/" "" "$(in_export git ls-files flow | tr '\n' ' ')"
	expect "flow: stderr lines naming flow" "" "$(grep -i flow "$errlog" || true)"
fi

# A pull that cannot proceed changes nothing and exits 3: greet.py has an
# uncommitted edit and the site has a newer one for it.
in_export sh -c "printf '# local\n' >> '$greet'"
sleep 1
set_greet 9
snapshot() {
	# shellcheck disable=SC2016 # the container's shell expands these
	in_export sh -c 'printf "%s %s %s %s" "$(git rev-parse HEAD)" "$(git rev-parse weg/site/export)" "$(git ls-files -s | sha256sum | cut -c1-16)" "$(git status --porcelain | sha256sum | cut -c1-16)"'
}
before="$(snapshot)"
rc=0
in_export /tmp/weg remote pull 2>"$tmp/dirty.err" || rc=$?
expect "pull 4: a dirty $greet exits" 3 "$rc"
echo "     pull 4: weg said: $(tail -n 3 "$tmp/dirty.err" | tr '\n' ' ')"
echo "     pull 4: before: $before"
echo "     pull 4: after:  $(snapshot)"
expect "pull 4: HEAD, site branch, index and status are unchanged" "$before" "$(snapshot)"
in_export git checkout -- "$greet"
in_export /tmp/weg remote pull 2>>"$errlog" || fail "pull 5: weg remote pull exited $?"
pass "pull 5: exit 0"
greet_holds "pull 5" 9
status "pull 5" ""
site_branch "pull 5"

if [[ -z "$flow" ]]; then
	expect "flow: stderr lines naming flow after every pull" "" "$(grep -i flow "$errlog" || true)"
fi

# Push. Every push runs with the Administrator key the clone saved, with
# stdin closed, so nobody can confirm a deletion.
rc=0
push_run() {
	rc=0
	in_export /tmp/weg remote push </dev/null >"$tmp/push.out" 2>"$1" || rc=$?
}
# write_greet <value>: sets greet.py to the script that returns value.
write_greet() {
	# shellcheck disable=SC2016 # the container's shell expands these
	in_export sh -c 'printf "%s" "$1" >"$2"' sh "frappe.response['message'] = $1" "$greet"
}
greet_on_site() {
	site "$admin" get "Server Script" "Weg Greet" | jq -c '{modified, script}'
}
in_sync() {
	expect "$1: weg/site/export against HEAD" "" "$(in_export git diff weg/site/export HEAD -- .)"
	if in_export test -e .weg/last_push_commit; then
		fail "$1: .weg/last_push_commit exists; the site branch replaced it"
	fi
	pass "$1: no .weg/last_push_commit"
}

# Round trip: a committed edit of greet.py reaches the site, a later site
# edit comes back with a pull, and both sides agree.
write_greet 20
in_export git commit -q -am 'push 1: edit greet'
push_run "$tmp/push1.err"
expect "push 1: exit" 0 "$rc"
echo "     push 1: weg printed: $(tr '\n' ';' <"$tmp/push.out")"
expect "push 1: the site's Weg Greet script" "frappe.response['message'] = 20" \
	"$(site "$admin" get "Server Script" "Weg Greet" | jq -j .script)"
in_sync "push 1"
status "push 1" ""
sleep 1
set_greet 21
in_export /tmp/weg remote pull 2>>"$errlog" || fail "round trip: weg remote pull exited $?"
pass "round trip: pull exit 0"
bytes "round trip: $greet equals the site's script" \
	"$(site "$admin" get "Server Script" "Weg Greet" | jq -j .script)" cat "$greet"
in_sync "round trip"
status "round trip" ""

# A stale modified: the site changed Weg Greet after the last pull, so a
# push of a local edit to it is refused, exit 3, and the site's copy is
# left byte for byte as it was.
sleep 1
set_greet 30
write_greet 31
in_export git commit -q -am 'push 2: edit greet over a site edit'
before="$(greet_on_site)"
push_run "$tmp/push2.err"
expect "push 2: a stale modified exits" 3 "$rc"
echo "     push 2: weg said: $(tail -n 3 "$tmp/push2.err" | tr '\n' ' ')"
grep -qF "Server Script Weg Greet" "$tmp/push2.err" ||
	fail "push 2: stderr does not name Server Script Weg Greet: $(cat "$tmp/push2.err")"
pass "push 2: stderr names Server Script Weg Greet"
echo "     push 2: site before: $before"
echo "     push 2: site after:  $(greet_on_site)"
expect "push 2: the site's Weg Greet modified and script are unchanged" "$before" "$(greet_on_site)"
in_export git revert --no-edit HEAD >/dev/null
in_export /tmp/weg remote pull 2>>"$errlog" || fail "push 2: weg remote pull after the revert exited $?"
greet_holds "push 2: pull after the revert" 30
in_sync "push 2"

# A deletion off a terminal without --allow-delete is refused, exit 3, and
# the document stays on the site.
in_export sh -c 'git rm -q desk/server_script/weg_desk.*'
in_export git commit -q -m 'push 3: delete Weg Desk'
push_run "$tmp/push3.err"
expect "push 3: a deletion without --allow-delete off a terminal exits" 3 "$rc"
echo "     push 3: weg said: $(tail -n 3 "$tmp/push3.err" | tr '\n' ' ')"
expect "push 3: the site still has Weg Desk" true "$(site "$admin" exists "Server Script" "Weg Desk")"
in_export git revert --no-edit HEAD >/dev/null
expect "push 3: weg/site/export against HEAD after the revert" "" "$(in_export git diff weg/site/export HEAD -- .)"

# Flow on v16: an Agent that links a Tool neither the site nor the push has
# is refused before anything is written; with the Tool and a Trigger added,
# the three are created Tool first, then Agent, then Trigger. The Trigger
# names another user in run_as than the Administrator key the push uses,
# and the run records whether the site kept it.
if [[ -n "$flow" ]]; then
	agent2=flow/flow_agent/weg_agent_two
	tool2=flow/flow_tool/weg_tool_two
	trigger2=flow/flow_trigger/weg_trigger_two
	in_export sh -c "jq '.name = \"Weg Agent Two\" | .title = \"Weg Agent Two\" | .tools = [{\"tool\": \"weg_tool_two\"}]' \
		flow/flow_agent/weg_agent.json >$agent2.json &&
		cp flow/flow_agent/weg_agent.instructions.jinja $agent2.instructions.jinja"
	in_export git add flow
	in_export git commit -q -m 'flow push 1: add Weg Agent Two'
	push_run "$tmp/flow1.err"
	expect "flow push 1: an Agent linking a missing Tool exits" 3 "$rc"
	echo "     flow push 1: weg said: $(tail -n 3 "$tmp/flow1.err" | tr '\n' ' ')"
	grep -qF "Flow Tool weg_tool_two" "$tmp/flow1.err" ||
		fail "flow push 1: stderr does not name Flow Tool weg_tool_two: $(cat "$tmp/flow1.err")"
	pass "flow push 1: stderr names Flow Tool weg_tool_two"
	expect "flow push 1: the site has Weg Agent Two" false "$(site "$admin" exists "Flow Agent" "Weg Agent Two")"

	in_export sh -c "jq '.name = \"weg_tool_two\" | .slug = \"weg_tool_two\" | .title = \"Weg Tool Two\"' \
		flow/flow_tool/weg_tool.json >$tool2.json &&
		printf 'def main():\n    return 3\n' >$tool2.py"
	in_export sh -c "jq '.name = \"Weg Trigger Two\" | .title = \"Weg Trigger Two\" | .agent = \"Weg Agent Two\" | .run_as = \"$dev_email\"' \
		flow/flow_trigger/weg_trigger.json >$trigger2.json &&
		cp flow/flow_trigger/weg_trigger.condition.py $trigger2.condition.py &&
		cp flow/flow_trigger/weg_trigger.prompt.jinja $trigger2.prompt.jinja"
	in_export git add flow
	in_export git commit -q -m 'flow push 2: add Weg Tool Two and Weg Trigger Two'
	push_run "$tmp/flow2.err"
	expect "flow push 2: exit" 0 "$rc"
	echo "     flow push 2: weg printed: $(tr '\n' ';' <"$tmp/push.out")"
	created=()
	for doc in "Flow Tool/weg_tool_two" "Flow Agent/Weg Agent Two" "Flow Trigger/Weg Trigger Two"; do
		created+=("$(site "$admin" get "${doc%%/*}" "${doc#*/}" | jq -r .creation)")
	done
	echo "     flow push 2: created Tool ${created[0]}, Agent ${created[1]}, Trigger ${created[2]}"
	[[ "${created[0]}" < "${created[1]}" && "${created[1]}" < "${created[2]}" ]] ||
		fail "flow push 2: not created in the order Tool, Agent, Trigger"
	pass "flow push 2: the site created Tool, then Agent, then Trigger"
	in_sync "flow push 2"
	status "flow push 2" ""
	run_as="$(in_export jq -r '.run_as // ""' "$trigger2.json")"
	if [[ -n "$run_as" ]]; then
		rewrite=no
		! grep -q run_as "$tmp/flow2.err" || rewrite=yes
		echo "     flow push 2: Weg Trigger Two sent with run_as $run_as under the Administrator key;" \
			"the site holds $(site "$admin" get "Flow Trigger" "Weg Trigger Two" | jq -r .run_as); rewrite reported: $rewrite"
	else
		echo "     flow push 2: Weg Trigger Two has no run_as"
	fi
fi

# Shell access: the helper and the local shell commands against the site.
# shellcheck source=scripts/real-frappe/shell.sh
source scripts/real-frappe/shell.sh

least="$(awk '{ printf "%.1f GB", $1 / 1024 / 1024 }' "$lowest")"
echo "     run: $((SECONDS - started))s; least free on /home: $least"
summary="$checks checks"
[[ -z "$reference" ]] || summary+="; replay tips equal: ${tips#, }"
echo "real-frappe v$version (frappe $bench_version): PASS ($summary)"
