#!/usr/bin/env bash
# The checks of scripts/real-frappe-bench.sh. It runs inside that script's
# container as the user weg, with nix, devbox and weg on PATH, and prints one
# ok or FAIL line per check. Every process it signals is one it started or
# one weg recorded for a bench it built.
set -euo pipefail

unset WEG_SITE
A="$HOME/a"
B="$HOME/b"
logs="$HOME/logs"
mkdir -p "$logs"

checks=0
pass() {
	checks=$((checks + 1))
	printf 'ok   %s\n' "$*"
}
fail() {
	printf 'FAIL %s\n' "$*"
	exit 1
}
# expect <label> <want> <got>
expect() {
	[[ "$3" == "$2" ]] || fail "$1: want '$2', got '$3'"
	pass "$1: $2"
}
# note prints a line that is not a check.
note() {
	printf '     %s\n' "$*"
}
lap=$SECONDS
timing() {
	note "time: $1 $((SECONDS - lap))s"
	lap=$SECONDS
}

# w <name> <args...>: runs weg in the current directory with stdin closed,
# stdout in $logs/<name>.out and stderr in $logs/<name>.err, and leaves the
# exit status in $rc.
rc=0
w() {
	local name="$1"
	shift
	rc=0
	weg "$@" </dev/null >"$logs/$name.out" 2>"$logs/$name.err" || rc=$?
}
# w_ok <name> <args...>: w that must exit 0.
w_ok() {
	w "$@"
	[[ $rc -eq 0 ]] || fail "$1: weg ${*:2} exited $rc:"$'\n'"$(tail -n 40 "$logs/$1.err")"
}
out() {
	cat "$logs/$1.out"
}
# py <code> [args]: the bench's own Python, for reading JSON.
py() {
	"$A/env/bin/python" -I -c "$@"
}

# a_toml <version> <site2: yes|no> writes bench A's weg.toml. It keeps the
# legacy [bench] table older weg versions wrote.
a_toml() {
	cat >"$A/weg.toml" <<EOF
[bench]
name = "a"

[frappe]
version = "$1"
database = "mariadb"

[apps.frappe]
url = "https://github.com/frappe/frappe"
branch = "version-$1"

[apps.erpnext]
url = "https://github.com/frappe/erpnext"
branch = "version-$1"

[[sites]]
name = "site1.localhost"
default = true
apps = ["frappe", "erpnext"]
EOF
	if [[ "$2" == yes ]]; then
		cat >>"$A/weg.toml" <<EOF

[[sites]]
name = "site2.localhost"
apps = ["frappe"]
EOF
	fi
}

state_has_site() {
	py 'import json, sys; print("yes" if sys.argv[2] in json.load(open(sys.argv[1])).get("sites", []) else "no")' \
		"$A/.weg/state.json" "$1"
}
state_hash() {
	sha256sum "$A/.weg/state.json" | cut -c1-16
}
# web_status <path>: the HTTP status of path on site1 through bench A's web.
web_status() {
	curl -s -o /dev/null -w '%{http_code}' "http://site1.localhost:8000$1"
}
# wait_web: waits up to 120s for site1 to answer ping over HTTP.
wait_web() {
	local _
	for _ in $(seq 1 120); do
		[[ "$(curl -s "http://site1.localhost:8000/api/method/ping" || true)" == *pong* ]] && return 0
		sleep 1
	done
	fail "$1: site1.localhost did not answer ping over HTTP within 120s"
}
# no_steps <name>: weg sync --json of the current bench plans nothing.
no_steps() {
	w_ok "$1" sync --json
	grep -q '"steps": \[\]' "$logs/$1.out" || fail "$1: the plan has steps:"$'\n'"$(out "$1")"
	grep -q '"version_change": {' "$logs/$1.out" && fail "$1: the plan holds a version change:"$'\n'"$(out "$1")"
	pass "$1: weg sync --json plans \"steps\": []"
}

# tidy drops what the container only caches, so the run holds less disk:
# store paths nothing references and uv's and yarn's download caches. It
# runs in bench A, whose devbox shell has uv and yarn.
tidy() {
	(
		cd "$A"
		nix-collect-garbage >/dev/null 2>&1 || true
		weg exec uv cache clean >/dev/null 2>&1 || true
		weg exec yarn cache clean >/dev/null 2>&1 || true
	)
	note "disk after $1: $(du -sh /nix/store "$HOME/.cache" "$A" 2>/dev/null | awk '{ printf "%s %s; ", $2, $1 }')free on the host's disk $(df -Ph / | awk 'NR == 2 { print $4 }')"
}

# (a) Bench A: Frappe 15 with ERPNext, built by weg sync through devbox.
mkdir -p "$A"
a_toml 15 yes
cd "$A"
w sync-a sync
[[ $rc -eq 0 ]] || fail "build: weg sync exited $rc:"$'\n'"$(tail -n 60 "$logs/sync-a.err")"
pass "build: weg sync built bench A ($(grep -c '^==> ' "$logs/sync-a.err") steps)"
timing "v15 build"
expect "build: env/bin/python" "Python 3.11" "$("$A/env/bin/python" --version | cut -d. -f1-2)"
w_ok node15 exec node --version
expect "build: Node through weg exec" v20 "$(out node15 | cut -d. -f1)"
w_ok mariadb15 exec mariadbd --version
note "build: $(out mariadb15)"
w_ok redis15 exec redis-server --version
note "build: $(out redis15 | cut -d' ' -f1-3)"
w_ok ping15 call frappe.ping
expect "build: weg call frappe.ping on site1" pong "$(out ping15)"
w_ok ping15b call frappe.ping --site site2.localhost
expect "build: weg call frappe.ping on site2" pong "$(out ping15b)"
w_ok apps15 py -c 'print(" ".join(frappe.get_installed_apps()))'
expect "build: apps on site1" "frappe erpnext" "$(out apps15)"
w_ok version15 bench version
note "build: $(tr '\n' ' ' <"$logs/version15.out")"
tidy "the v15 build"

# (b) Seeded records on site1, through weg call and weg doc new. The API
# Server Script needs server scripts on, which sync leaves alone.
w_ok server-scripts bench set-config -gp server_script_enabled 1
customer="Weg Seed Customer"
w_ok seed-customer call frappe.client.insert --args \
	"{\"doc\": {\"doctype\": \"Customer\", \"customer_name\": \"$customer\", \"customer_type\": \"Company\"}}"
w_ok seed-uom doc new UOM --data '{"uom_name": "Weg Unit"}'
w_ok seed-group doc new "Item Group" --data '{"item_group_name": "Weg Items", "is_group": 0}'
w_ok seed-item doc new Item --data \
	'{"item_code": "WEG-ITEM-1", "item_name": "Weg Seed Item", "item_group": "Weg Items", "stock_uom": "Weg Unit", "is_stock_item": 0}'
w_ok seed-field doc new "Custom Field" --data \
	'{"dt": "Customer", "fieldname": "weg_note", "label": "Weg Note", "fieldtype": "Data", "insert_after": "customer_name"}'
w_ok seed-script doc new "Server Script" --data \
	'{"name": "Weg Seed Api", "script_type": "API", "api_method": "weg_seed_api", "allow_guest": 1, "script": "frappe.response[\"message\"] = \"seeded\""}'
w_ok seed-note doc set Customer "$customer" --data '{"weg_note": "kept across versions"}'
# fields <name> <doctype> <docname> <fields...>: the named fields of a
# document as one line, read with weg doc get.
fields() {
	local name="$1" doctype="$2" docname="$3"
	shift 3
	w_ok "$name" doc get "$doctype" "$docname" --json
	py 'import json, sys; d = json.load(open(sys.argv[1])); print("|".join(str(d.get(f)) for f in sys.argv[2:]))' \
		"$logs/$name.out" "$@"
}
seed_customer="$customer|Company|kept across versions"
seed_item="WEG-ITEM-1|Weg Seed Item|Weg Items|Weg Unit"
seed_field="Customer-weg_note|Data|Weg Note"
seed_script="Weg Seed Api|API|weg_seed_api"
seeded() {
	expect "$1: Customer" "$seed_customer" "$(fields "$1-customer" Customer "$customer" customer_name customer_type weg_note)"
	expect "$1: Item" "$seed_item" "$(fields "$1-item" Item WEG-ITEM-1 item_code item_name item_group stock_uom)"
	expect "$1: Custom Field" "$seed_field" "$(fields "$1-field" "Custom Field" Customer-weg_note name fieldtype label)"
	expect "$1: Server Script" "$seed_script" "$(fields "$1-script" "Server Script" "Weg Seed Api" name script_type api_method)"
}
seeded seed
timing "seed"

# (c) A second sync right after the build plans nothing.
no_steps second-sync

# (d) The default site: neither --site nor WEG_SITE, a weg.toml that keeps
# [bench], and two sites, of which site1 is the default.
w_ok default-doc doc get Customer "$customer" --json
expect "default site: weg doc get Customer reads site1's record" "$customer" \
	"$(py 'import json, sys; print(json.load(open(sys.argv[1]))["name"])' "$logs/default-doc.out")"
w_ok default-py py -c 'print(frappe.local.site)'
expect "default site: weg py -c 'print(frappe.local.site)'" site1.localhost "$(out default-py)"

# (e) A site removed from weg.toml is kept and named with its drop command;
# the explicit drop forgets it.
a_toml 15 no
w_ok kept-sync sync
grep -q 'weg site drop site2.localhost' "$logs/kept-sync.out" ||
	fail "kept site: sync does not name weg site drop site2.localhost:"$'\n'"$(out kept-sync)"
pass "kept site: sync names 'weg site drop site2.localhost'"
note "kept site: $(grep 'site2' "$logs/kept-sync.out")"
expect "kept site: state.json still lists site2.localhost" yes "$(state_has_site site2.localhost)"
w_ok kept-db db query --site site2.localhost 'select count(*) as n from tabUser' --json
pass "kept site: site2's database answers ($(tr -d ' \n' <"$logs/kept-db.out"))"
w_ok drop site drop site2.localhost --destroy
note "drop: $(tr '\n' ' ' <"$logs/drop.err" | cut -c1-300)"
expect "drop: state.json lists site2.localhost" no "$(state_has_site site2.localhost)"
[[ ! -e "$A/sites/site2.localhost" ]] || fail "drop: sites/site2.localhost is still there"
pass "drop: sites/site2.localhost is gone"
ls "$A/.weg/backups/site2.localhost/"* >/dev/null 2>&1 || fail "drop: no backup of site2 in .weg/backups/site2.localhost"
pass "drop: the backup before the drop is in .weg/backups/site2.localhost"
no_steps after-drop
timing "kept and dropped site"

# (f) Services: start, a second bench, the daemon killed with its socket
# removed, and stop.
# pgids <bench>: the launcher and child process groups procs.json records.
pgids() {
	py 'import json, sys
r = json.load(open(sys.argv[1]))
print(" ".join(str(g["pid"]) for g in [r["launcher"]] + r.get("children", []) if g["pid"]))' "$1/.weg/run/procs.json"
}
alive() {
	kill -0 -- "-$1" 2>/dev/null
}
# not_running <status.json>: the processes a weg status --json lists as
# anything but Running, or "none".
not_running() {
	py 'import json, sys
ps = json.load(open(sys.argv[1]))["services"]["processes"]
print(", ".join(p["name"] + " " + p["status"] for p in ps if p["status"] != "Running") or "none")' "$1"
}
w_ok start-a start
w_ok status-a status --json
expect "start: weg status --json running" True \
	"$(py 'import json, sys; print(json.load(open(sys.argv[1]))["services"]["running"])' "$logs/status-a.out")"
expect "start: A's processes not running" none "$(not_running "$logs/status-a.out")"
wait_web "start"
expect "start: HTTP ping on site1" pong "$(curl -s http://site1.localhost:8000/api/method/ping | py 'import json, sys; print(json.load(sys.stdin)["message"])')"
expect "start: the API Server Script answers" seeded \
	"$(curl -s http://site1.localhost:8000/api/method/weg_seed_api | py 'import json, sys; print(json.load(sys.stdin)["message"])')"

mkdir -p "$B"
cat >"$B/weg.toml" <<EOF
[frappe]
version = "15"
database = "mariadb"

[apps.frappe]
path = "$A/apps/frappe"

[services.web]
port = 8010
socket_port = 9010
EOF
cd "$B"
w_ok sync-b sync
w_ok start-b start
# B's frappe lives in A; every process must still run as B's own, which
# a scheduler or socketio that took A's lock or ports would not.
sleep 10
w_ok status-b status --json
expect "lifecycle: B's processes not running after 10s" none "$(not_running "$logs/status-b.out")"
cd "$A"
a_groups="$(pgids "$A")"
b_groups="$(pgids "$B")"
note "lifecycle: A records groups $a_groups"
note "lifecycle: B records groups $b_groups"
for g in $a_groups; do alive "$g" || fail "lifecycle: A's group $g is not running before the kill"; done
for g in $b_groups; do alive "$g" || fail "lifecycle: B's group $g is not running before the kill"; done
pass "lifecycle: every group of A and B runs"
read -r launcher sock < <(py 'import json, sys; r = json.load(open(sys.argv[1])); print(r["launcher"]["pid"], r["socket"])' "$A/.weg/run/procs.json")
# The launcher group holds devbox and process-compose; the services run
# in groups of their own and outlive it.
kill -KILL -- "-$launcher"
rm -f "$sock"
note "lifecycle: killed A's launcher group $launcher (devbox and process-compose) with SIGKILL and removed $sock"
w status-killed status --json
note "lifecycle: weg status --json with the daemon gone: running $(py 'import json, sys; print(json.load(open(sys.argv[1]))["services"]["running"])' "$logs/status-killed.out" 2>/dev/null || echo "? (exit $rc)")"
w_ok stop-a stop
note "lifecycle: weg stop said: $(tr '\n' ' ' <"$logs/stop-a.err" | cut -c1-300)"
for g in $a_groups; do
	if alive "$g"; then fail "lifecycle: A's group $g is still alive after weg stop"; fi
done
pass "lifecycle: none of A's groups is alive after weg stop"
for g in $b_groups; do alive "$g" || fail "lifecycle: B's group $g was stopped with A"; done
pass "lifecycle: every group of B still runs"
cd "$B"
w_ok stop-b stop
for g in $b_groups; do
	if alive "$g"; then fail "lifecycle: B's group $g is still alive after its weg stop"; fi
done
pass "lifecycle: weg stop in B stopped all of B"
cd "$A"
rm -rf "$B"
timing "lifecycle"
tidy "the lifecycle checks"

# (g) The change to Frappe 16.
a_toml 16 no
before="$(state_hash)"
w vc-refused sync
expect "version change: weg sync without --allow-version-change exits" 3 "$rc"
note "version change: weg said: $(tail -n 2 "$logs/vc-refused.err" | tr '\n' ' ')"
expect "version change: state.json unchanged" "$before" "$(state_hash)"
expect "version change: apps/frappe still on" version-15 "$(git -C "$A/apps/frappe" rev-parse --abbrev-ref HEAD)"

# lock_free <path>: nobody holds the flock on path.
lock_free() {
	[[ ! -e "$1" ]] || flock -n "$1" true
}
migrate_free() {
	lock_free "$A/.weg/run/migrate-site1.localhost.lock" &&
		lock_free "$A/sites/site1.localhost/locks/bench_migrate.lock"
}
done_steps() {
	py 'import json, sys; print(" ".join((json.load(open(sys.argv[1])).get("version_change") or {}).get("done", [])))' "$A/.weg/state.json"
}
# interrupt <name> <pattern>: runs the change in the background and sends
# weg SIGINT once its stderr shows migrate running and a line matching
# pattern after the migrate step began. weg must stop the migrate and exit
# 130.
interrupt() {
	local name="$1" pattern="$2" log="$logs/$1.err" pid
	weg sync --allow-version-change </dev/null >"$logs/$name.out" 2>"$log" &
	pid=$!
	until awk -v p="$pattern" '/^==> migrate/ { m = 1 } m && $0 ~ p { f = 1 } END { exit !f }' "$log"; do
		if ! kill -0 "$pid" 2>/dev/null; then
			rc=0
			wait "$pid" || rc=$?
			fail "$name: weg sync ended (exit $rc) before migrate printed '$pattern':"$'\n'"$(tail -n 40 "$log")"
		fi
		sleep 0.2
	done
	note "$name: SIGINT at: $(tr '\r' '\n' <"$log" | grep -a -- "$pattern" | tail -n 1 | cut -c1-120)"
	kill -INT "$pid"
	rc=0
	wait "$pid" || rc=$?
	expect "$name: weg sync --allow-version-change exits" 130 "$rc"
	migrate_free || fail "$name: a migrate lock is still held after weg exited"
	pass "$name: no migrate holds weg's or Frappe's migrate lock"
	note "$name: done: $(done_steps)"
}
interrupt vc-kill-1 'Updating DocTypes'
timing "change up to the first kill"
interrupt vc-kill-2 '^Executing '
timing "rerun up to the second kill"
w vc-done sync --allow-version-change
[[ $rc -eq 0 ]] || fail "version change: the rerun exited $rc:"$'\n'"$(tail -n 60 "$logs/vc-done.err")"
pass "version change: the rerun completed"
timing "rerun to completion"
note "version change: steps run by the last rerun: $(grep '^==> ' "$logs/vc-done.err" | cut -c5- | tr '\n' ' ')"
expect "v16: env/bin/python" "Python 3.14" "$("$A/env/bin/python" --version | cut -d. -f1-2)"
w_ok node16 exec node --version
expect "v16: Node through weg exec" v24 "$(out node16 | cut -d. -f1)"
w_ok version16 bench version
note "v16: $(tr '\n' ' ' <"$logs/version16.out")"
expect "v16: apps/frappe on" version-16 "$(git -C "$A/apps/frappe" rev-parse --abbrev-ref HEAD)"
expect "v16: apps/erpnext on" version-16 "$(git -C "$A/apps/erpnext" rev-parse --abbrev-ref HEAD)"
seeded v16
w_ok ping16 call frappe.ping
expect "v16: weg call frappe.ping" pong "$(out ping16)"
expect "v16: HTTP ping on site1" pong "$(curl -s http://site1.localhost:8000/api/method/ping | py 'import json, sys; print(json.load(sys.stdin)["message"])')"
note "v16: /banking answers $(web_status /banking)"
no_steps v16-second-sync
backup_config="$(py 'import json, sys
st = json.load(open(sys.argv[1]))
print(st["version_change"]["backups"]["site1.localhost"]["site_config"])' "$A/.weg/state.json")"
note "v16: site_config.json keys added by the change: $(py 'import json, sys
old, new = json.load(open(sys.argv[1])), json.load(open(sys.argv[2]))
print(", ".join(f"{k}={new[k]!r}"[:80] for k in sorted(set(new) - set(old))) or "none")' "$backup_config" "$A/sites/site1.localhost/site_config.json")"

tidy "the change to v16"

# (h) Going back to Frappe 15, as docs/version-change.md says.
late="Weg Late Customer"
w_ok late call frappe.client.insert --args \
	"{\"doc\": {\"doctype\": \"Customer\", \"customer_name\": \"$late\", \"customer_type\": \"Individual\"}}"
pass "back: added $late on v16"
a_toml 15 no
w back-refused sync
expect "back: weg sync without --allow-version-change exits" 3 "$rc"
w back-code sync --allow-version-change
[[ $rc -eq 0 ]] || fail "back: weg sync --allow-version-change exited $rc:"$'\n'"$(tail -n 60 "$logs/back-code.err")"
pass "back: weg sync --allow-version-change put the v15 code back"
note "back: $(grep -a 'weg site restore' "$logs/back-code.out" "$logs/back-code.err" | head -n 1)"
expect "back: apps/frappe on" version-15 "$(git -C "$A/apps/frappe" rev-parse --abbrev-ref HEAD)"
w back-awaiting sync
expect "back: weg sync before the restore exits" 3 "$rc"
w_ok restore site restore site1.localhost --from-version-change --overwrite
pass "back: weg site restore site1.localhost --from-version-change --overwrite"
w back-build sync
[[ $rc -eq 0 ]] || fail "back: the final weg sync exited $rc:"$'\n'"$(tail -n 60 "$logs/back-build.err")"
grep -q '^==> build' "$logs/back-build.err" || fail "back: the final weg sync did not build"
pass "back: the final weg sync built the v15 assets and exited 0"
timing "going back"
expect "back: env/bin/python" "Python 3.11" "$("$A/env/bin/python" --version | cut -d. -f1-2)"
w_ok version-back bench version
note "back: $(tr '\n' ' ' <"$logs/version-back.out")"
seeded back
w late-gone doc get Customer "$late" --json
[[ $rc -ne 0 ]] || fail "back: $late is still on the site"
pass "back: $late, added on v16, is gone (weg doc get exits $rc)"
for app in frappe erpnext; do
	expect "back: git status --porcelain in apps/$app" "" "$(git -C "$A/apps/$app" status --porcelain)"
done
wait_web back
expect "back: /banking answers" 404 "$(web_status /banking)"
no_steps back-second-sync
w_ok stop-final stop
timing "checks after going back"

echo "bench-run: PASS ($checks checks)"
