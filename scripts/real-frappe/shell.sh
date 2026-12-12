# shellcheck shell=bash disable=SC2154 # the sourcing script sets the globals
# Sourced by scripts/real-frappe.sh after its push checks; it uses that
# script's dc, in_e2e, pass, fail and expect, and its root, tmp, version,
# admin and bench_version.
#
# It runs the helper's pytest suite against the real framework, every shell
# command against the site through a weg bench that links the image's
# apps, env and sites, the helper's fd 3 probe behind each wrapper (devbox
# on the host, through fd3-devbox.sh), and records the status of the REST
# v2 endpoints. The image's bench is left as it was apart from ToDo rows.

image_bench=/home/frappe/frappe-bench
wb=/tmp/wegbench
bench_python="$image_bench/env/bin/python"

# shellcheck disable=SC2016 # the container's shell expands these
dc exec -T backend sh -c 'mkdir "$1" && ln -s "$2/apps" "$2/env" "$2/sites" "$1/"' sh "$wb" "$image_bench"
# shellcheck disable=SC2016 # the container's shell expands it
dc exec -T backend sh -c 'cat >"$1/weg.toml"' sh "$wb" <<EOF
[frappe]
version = "$version"
database = "mariadb"

[apps.frappe]
url = "https://github.com/frappe/frappe"
branch = "version-$version"

[[sites]]
name = "localhost"
default = true
apps = ["frappe"]
EOF
pass "shell: weg bench at $wb links the image's apps, env and sites"

# pip_target <dir> <package>: installs package into dir for the bench's
# Python without changing the bench's environment.
pip_target() {
	dc exec -T -e PIP_DISABLE_PIP_VERSION_CHECK=1 backend \
		"$bench_python" -m pip install -q --target "$1" "$2" >&2 ||
		fail "shell: pip install --target $1 $2 exited $?"
}

# The helper's pytest suite, live tests included, against the real site.
dc cp internal/frappe/helper backend:/tmp/helper >&2
pip_target /tmp/pylib pytest
pytest_out="$tmp/pytest.out"
rc=0
dc exec -T -w /tmp/helper -e PYTHONPATH=/tmp/pylib -e PYTHONDONTWRITEBYTECODE=1 \
	-e WEG_HELPER_LIVE_SITES_DIR="$image_bench/sites" -e WEG_HELPER_LIVE_SITE=localhost \
	backend "$bench_python" -m pytest -q -p no:cacheprovider -rs /tmp/helper/tests >"$pytest_out" 2>&1 || rc=$?
pytest_summary="$(tail -n 1 "$pytest_out")"
echo "     helper pytest: $pytest_summary"
[[ $rc -eq 0 ]] || fail "shell: helper pytest exited $rc:"$'\n'"$(tail -n 40 "$pytest_out")"
[[ "$pytest_summary" =~ ^[0-9]+\ passed\ in\  ]] ||
	fail "shell: helper pytest skipped or failed tests: $pytest_summary"$'\n'"$(grep -i skip "$pytest_out" || true)"
live_count="$(dc exec -T -w /tmp/helper -e PYTHONPATH=/tmp/pylib -e PYTHONDONTWRITEBYTECODE=1 \
	backend "$bench_python" -m pytest -q -p no:cacheprovider --collect-only -m live /tmp/helper/tests |
	grep -c '::' || true)"
[[ "$live_count" -gt 0 ]] || fail "shell: no live helper tests were collected"
pass "shell: helper pytest: $pytest_summary, $live_count of them live"

# wegb runs weg on the weg bench through -C, from /tmp/e2e.
wegb() {
	in_e2e backend /tmp/weg -C "$wb" "$@"
}
# weg_in_bench runs weg with the weg bench as its working directory. The
# bench passthrough needs it: its flag parsing is off so Frappe gets the
# arguments verbatim, and that also leaves a -C before bench unparsed.
weg_in_bench() {
	dc exec -T -w "$wb" -e GIT_CONFIG_GLOBAL=/dev/null backend /tmp/weg "$@"
}
weg_fn=wegb
# weg_run <label> <command...>: runs weg in the weg bench with stdin
# closed, and leaves stdout in $out, stderr in $tmp/shell.err and the exit
# status in $rc.
out=""
weg_run() {
	local label="$1"
	shift
	rc=0
	out="$("$weg_fn" "$@" </dev/null 2>"$tmp/shell.err")" || rc=$?
	echo "     $label: weg $* -> exit $rc" >&2
}
# weg_ok <label> <command...>: weg_run that must exit 0 with stdout as data.
weg_ok() {
	weg_run "$@"
	[[ $rc -eq 0 ]] || fail "$1: exited $rc: $(cat "$tmp/shell.err")"
}
# json_ok <label> <command...>: weg_ok whose stdout must be one JSON value.
json_ok() {
	weg_ok "$@"
	jq -e . >/dev/null <<<"$out" || fail "$1: stdout is not JSON: $out"
}

# doc: a ToDo round trip.
weg_ok "doc new" doc new ToDo description=weg-e2e
todo="$out"
[[ "$todo" =~ ^[^[:space:]]+$ ]] || fail "doc new: stdout is not one name: '$todo'"
pass "doc new: stdout is the name $todo"
json_ok "doc get" doc get ToDo "$todo" --json
expect "doc get --json: name and description" "$todo weg-e2e" "$(jq -r '"\(.name) \(.description)"' <<<"$out")"
weg_ok "doc set" doc set ToDo "$todo" status=Closed
weg_ok "doc get --jq" doc get ToDo "$todo" --jq .status
expect "doc set: status after the set" Closed "$out"
json_ok "doc list" doc list ToDo --fields name,status --filters '{"description":"weg-e2e"}' --json
expect "doc list --json" "[{\"name\":\"$todo\",\"status\":\"Closed\"}]" "$(jq -c . <<<"$out")"
weg_run "doc delete" doc delete ToDo "$todo"
expect "doc delete: without --allow-delete off a terminal exits" 3 "$rc"
expect "doc delete: stdout of the refusal" "" "$out"
weg_ok "doc get after the refusal" doc get ToDo "$todo" --jq .name
expect "doc delete: the refused ToDo still exists" "$todo" "$out"
weg_ok "doc delete --allow-delete" doc delete ToDo "$todo" --allow-delete
weg_run "doc get after the delete" doc get ToDo "$todo" --json
expect "doc get: a deleted ToDo exits" 1 "$rc"
expect "doc get: stdout for the deleted ToDo" "" "$out"
grep -qF "DoesNotExistError: ToDo $todo not found" "$tmp/shell.err" ||
	fail "doc get: stderr does not report the deleted ToDo as not found: $(cat "$tmp/shell.err")"
pass "doc get: stderr names DoesNotExistError for the deleted ToDo"

# call: a whitelisted method, and one that is not.
weg_ok "call ping" call frappe.ping
expect "call frappe.ping" pong "$out"
weg_run "call now" call frappe.utils.now
expect "call frappe.utils.now exits" 1 "$rc"
grep -qF PermissionError "$tmp/shell.err" || fail "call frappe.utils.now: stderr does not name PermissionError: $(cat "$tmp/shell.err")"
pass "call frappe.utils.now: stderr names PermissionError"
expect "call frappe.utils.now: stdout" "" "$out"

# db query: read-only by default, writes with --write.
json_ok "db query" db query 'SELECT name FROM tabUser WHERE name="Administrator"' --json
expect "db query --json" '[{"name":"Administrator"}]' "$(jq -c . <<<"$out")"
weg_ok "doc new for the query" doc new ToDo description=weg-e2e-query status=Closed
query_todo="$out"
open_count='SELECT COUNT(*) AS n FROM tabToDo WHERE description="weg-e2e-query" AND status="Open"'
open_all='UPDATE tabToDo SET status="Open" WHERE description="weg-e2e-query"'
json_ok "db query count" db query "$open_count" --json
expect "db query: open weg-e2e-query ToDos before" 0 "$(jq -r '.[0].n' <<<"$out")"
weg_run "db query update" db query "$open_all"
expect "db query: an UPDATE without --write exits" 3 "$rc"
expect "db query: stdout of the refusal" "" "$out"
json_ok "db query count" db query "$open_count" --json
expect "db query: open weg-e2e-query ToDos after the refusal" 0 "$(jq -r '.[0].n' <<<"$out")"
weg_ok "db query update --write" db query "$open_all" --write
json_ok "db query count" db query "$open_count" --json
expect "db query: open weg-e2e-query ToDos after --write" 1 "$(jq -r '.[0].n' <<<"$out")"
weg_ok "doc delete the query ToDo" doc delete ToDo "$query_todo" --allow-delete

# py: -c, a file and stdin; what the code prints is stdout.
weg_ok "py -c" py -c 'print(frappe.local.site)'
expect "py -c 'print(frappe.local.site)'" localhost "$out"
# shellcheck disable=SC2016 # the container's shell expands it
dc exec -T backend sh -c 'printf "%s\n" "$1" >/tmp/e2e/weg_e2e.py' sh 'print(frappe.db.get_value("User", "Administrator", "name"))'
weg_ok "py file" py /tmp/e2e/weg_e2e.py
expect "py <file>" Administrator "$out"
rc=0
out="$(printf 'print(6 * 7)\n' | wegb py - 2>"$tmp/shell.err")" || rc=$?
expect "py - from stdin: exit" 0 "$rc"
expect "py - from stdin" 42 "$out"

# bench passthrough, run from the bench (see weg_in_bench).
weg_fn=weg_in_bench
weg_ok "bench list-apps" bench --site localhost list-apps
grep -q '^frappe' <<<"$out" || fail "bench list-apps: frappe is not listed: $out"
pass "bench --site localhost list-apps lists frappe"
weg_ok "bench version" bench version
pass "bench version: exit 0 ($(tr '\n' ' ' <<<"$out" | sed 's/ $//'))"
weg_fn=wegb

# exec: the command runs in the bench with the site in its environment.
# shellcheck disable=SC2016 # the container's shell expands it
weg_ok "exec" exec -- sh -c 'echo $FRAPPE_SITE'
expect "exec -- sh -c 'echo \$FRAPPE_SITE'" localhost "$out"

# The fd 3 probe behind each wrapper the container can run: none, uv and
# two that take fd 3 away, where the helper must reply in the file.
CGO_ENABLED=0 go test -c -o "$tmp/frappe.test" ./internal/frappe
dc cp "$tmp/frappe.test" backend:/tmp/frappe.test >&2
uv_path=/tmp/uvlib/bin
if image_uv="$(dc exec -T backend sh -c 'command -v uv')"; then
	uv_path="$(dirname "$image_uv")"
	echo "     probe: the image has uv at $image_uv" >&2
else
	pip_target /tmp/uvlib uv
fi
echo "     probe: $(dc exec -T backend "$uv_path/uv" --version)"
for wrapper in none uv close-fd3 devnull-fd3; do
	want=fd3
	case "$wrapper" in close-fd3 | devnull-fd3) want="file" ;; esac
	rc=0
	# shellcheck disable=SC2016 # the container's shell expands it
	probe_out="$(dc exec -T -e WEG_LIVE_PROBE_BENCH="$wb" -e WEG_LIVE_PROBE_WRAPPER="$wrapper" \
		-e WEG_LIVE_PROBE_WANT="$want" backend sh -c 'PATH="$1:$PATH"; shift; exec "$@"' sh "$uv_path" \
		/tmp/frappe.test -test.run '^TestProbeLive$' -test.v -test.count=1 2>&1)" || rc=$?
	if [[ $rc -ne 0 ]] || ! grep -q -- '--- PASS: TestProbeLive' <<<"$probe_out"; then
		fail "probe: wrapper $wrapper, want $want: exit $rc:"$'\n'"$probe_out"
	fi
	pass "fd3 probe in the container: $(grep -o 'wrapper [^ ]*: channel .*' <<<"$probe_out")"
done
devbox_out="$(scripts/real-frappe/fd3-devbox.sh "$version" "$tmp/frappe.test")" ||
	fail "probe: fd3-devbox.sh exited $?"
while IFS= read -r line; do
	pass "${line#ok   }"
done <<<"$devbox_out"

# REST v2: the status of the discovery endpoints, recorded and not judged.
# shellcheck disable=SC2016 # Python, not shell
rest_v2="$(in_e2e -e "WEG_TOKEN=$admin" backend "$bench_python" -c '
import os, urllib.error, urllib.request
for path in ("/api/v2/document/ToDo?limit=1", "/api/v2/doctype/ToDo/meta"):
    req = urllib.request.Request("http://localhost:8000" + path,
        headers={"Host": "localhost", "Authorization": "token " + os.environ["WEG_TOKEN"]})
    try:
        status = urllib.request.urlopen(req, timeout=30).status
    except urllib.error.HTTPError as err:
        status = err.code
    print(f"GET {path} {status}")
')"
while IFS= read -r line; do
	echo "     REST v2 on frappe $bench_version: $line"
done <<<"$rest_v2"
