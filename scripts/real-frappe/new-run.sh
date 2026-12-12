#!/usr/bin/env bash
# The checks of scripts/real-frappe-new.sh. It runs inside that script's
# container as the user weg, with PATH=/usr/local/bin:/usr/bin:/bin and no
# devbox, uv or Nix installed, and prints one ok or FAIL line per check.
# Every process it signals is one weg recorded for a project it built here.
set -euo pipefail

unset WEG_SITE
logs="$HOME/logs"
tools="$HOME/.local/share/weg/tools/bin"
nix_bin="$HOME/.nix-profile/bin"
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
# w_exit <want> <name> <args...>: w that must exit with want.
w_exit() {
	local want="$1"
	shift
	w "$@"
	[[ $rc -eq "$want" ]] || fail "$1: weg ${*:2} exited $rc, want $want:"$'\n'"$(tail -n 40 "$logs/$1.err")"
	pass "$1: weg ${*:2} exits $want"
}
out() {
	cat "$logs/$1.out"
}
# empty_stdout <name>: the command printed nothing on stdout.
empty_stdout() {
	[[ ! -s "$logs/$1.out" ]] || fail "$1: stdout is not empty:"$'\n'"$(head -c 2000 "$logs/$1.out")"
	pass "$1: stdout is empty"
}
# py <code> [args]: the current bench's own Python ($bench/env/bin/python),
# for reading JSON; the machine has no Python of its own.
bench=""
py() {
	"$bench/env/bin/python" -I -c "$@"
}
# doc_round_trip <name>: weg doc new then doc get on the default site, with
# only the new name and then only the document on stdout.
doc_round_trip() {
	local text="weg round trip in $1"
	w_ok "$1-doc-new" doc new ToDo description="$text"
	local name
	name="$(out "$1-doc-new")"
	[[ "$(wc -l <"$logs/$1-doc-new.out")" -eq 1 && "$name" =~ ^[A-Za-z0-9]+$ ]] ||
		fail "$1: weg doc new printed more than the new name:"$'\n'"$(out "$1-doc-new")"
	pass "$1: weg doc new ToDo printed only its name ($name)"
	w_ok "$1-doc-get" doc get ToDo "$name" --json
	expect "$1: weg doc get ToDo --json, stdout one JSON document" "$name|$text" \
		"$(py 'import json, sys; d = json.load(open(sys.argv[1])); print(d["name"], d["description"], sep="|")' "$logs/$1-doc-get.out")"
}
# wait_web <label> <site>: waits up to 120s for site to answer ping over
# HTTP on port 8000.
wait_web() {
	local _
	for _ in $(seq 1 120); do
		[[ "$(curl -s "http://$2:8000/api/method/ping" || true)" == *pong* ]] && { pass "$1: HTTP ping on $2 answers pong"; return 0; }
		sleep 1
	done
	fail "$1: $2 did not answer ping over HTTP within 120s"
}
# no_steps <name>: weg sync --json of the current project plans nothing.
no_steps() {
	w_ok "$1" sync --json
	grep -q '"steps": \[\]' "$logs/$1.out" || fail "$1: the plan has steps:"$'\n'"$(out "$1")"
	pass "$1: a second weg sync --json plans \"steps\": []"
}
# running <name>: services.running of weg status --json.
running() {
	py 'import json, sys; print(json.load(open(sys.argv[1]))["services"]["running"])' "$logs/$1.out"
}
# pgids <project>: the launcher and child process groups procs.json records.
pgids() {
	py 'import json, sys
r = json.load(open(sys.argv[1]))
print(" ".join(str(g["pid"]) for g in [r["launcher"]] + r.get("children", []) if g["pid"]))' "$1/.weg/run/procs.json"
}
alive() {
	kill -0 -- "-$1" 2>/dev/null
}
# write_fail_test <module dir>: a test module with one failing unittest.
write_fail_test() {
	cat >"$1/tests/test_fail.py" <<'EOF'
import unittest


class TestFail(unittest.TestCase):
	def test_fails(self):
		self.assertEqual(1, 2)
EOF
}
# outside_home <label> <marker>: nothing outside the user's home, /nix,
# /tmp and the kernel's file systems is newer than marker. As weg: a
# directory weg cannot read it cannot write into either; the host script
# repeats the search as root at the end.
outside_home() {
	local changed
	changed="$(find / -xdev \( -path "$HOME" -o -path /nix -o -path /tmp -o -path /proc -o -path /sys -o -path /dev \) -prune \
		-o -newer "$2" -print 2>/dev/null || true)"
	[[ -z "$changed" ]] || fail "$1: files outside $HOME, /nix and /tmp changed:"$'\n'"$changed"
	pass "$1: nothing outside $HOME, /nix and /tmp changed"
}
# pinned_tools <label>: devbox and uv are in weg's tool directory and are
# the binaries inside the pinned archives, whose sha256 equal the pins.
pinned=""
pinned_tools() {
	local tool version url sum member
	while read -r tool version url sum member; do
		[[ -x "$tools/$tool" ]] || fail "$1: $tools/$tool is missing"
		if [[ -z "$pinned" ]]; then
			curl -fsSL "$url" -o "/tmp/$tool.tgz"
			expect "$1: sha256 of the pinned $tool $version archive" "$sum" "$(sha256sum "/tmp/$tool.tgz" | cut -d' ' -f1)"
			tar -xzOf "/tmp/$tool.tgz" "$member" | sha256sum | cut -d' ' -f1 >"/tmp/$tool.sha256"
			rm -f "/tmp/$tool.tgz"
		fi
		expect "$1: $tools/$tool is $member of that archive" "$(cat "/tmp/$tool.sha256")" \
			"$(sha256sum "$tools/$tool" | cut -d' ' -f1)"
	done </tmp/pins.txt
	pinned=1
}
# tidy <label>: drops what only caches: the download caches, which live in
# a tmpfs, and the store paths no project references any more.
tidy() {
	rm -rf "${HOME:?}/.cache/"* "$HOME/.cache/".[!.]* 2>/dev/null || true
	"$nix_bin/nix-collect-garbage" >/dev/null 2>&1 || true
	note "disk after $1: /nix/store $(du -sh /nix/store 2>/dev/null | cut -f1), $HOME $(du -sh "$HOME" 2>/dev/null | cut -f1), free on the host's disk $(df -Ph / | awk 'NR == 2 { print $4 }')"
}

# app_project <name> <frappe>: steps 4 to 9 of the run for an app layout
# project on that Frappe version.
app_project() {
	local name="$1" v="$2" site="$1.localhost" marker="/tmp/marker-$1"
	cd "$HOME"
	touch "$marker"
	[[ -e /tmp/marker-first ]] || cp -p "$marker" /tmp/marker-first
	lap=$SECONDS
	w "$name-new" new "$name" --frappe "$v" --yes
	[[ $rc -eq 0 ]] || fail "$name: weg new $name --frappe $v --yes exited $rc:"$'\n'"$(tail -n 60 "$logs/$name-new.err")"
	pass "$name: weg new $name --frappe $v --yes built the app ($(grep -c '^==> ' "$logs/$name-new.err") steps)"
	timing "v$v app build"
	empty_stdout "$name-new"
	pinned_tools "$name"
	outside_home "$name" "$marker"
	bench="$HOME/$name/.weg/bench"
	expect "$name: the bench is in .weg/bench" yes "$([[ -x "$bench/env/bin/python" ]] && echo yes || echo no)"
	expect "$name: the app is linked into the bench" "$HOME/$name" "$(readlink -f "$bench/apps/$name")"

	cd "$HOME/$name"
	w_ok "$name-version" bench version
	note "$name: $("$bench/env/bin/python" --version), $(tr '\n' ' ' <"$logs/$name-version.out")"
	no_steps "$name-second-sync"

	w_ok "$name-start" start
	empty_stdout "$name-start"
	w_ok "$name-status" status --json
	expect "$name: weg status --json running" True "$(running "$name-status")"
	wait_web "$name" "$site"
	doc_round_trip "$name"
	timing "v$v start and doc"

	write_fail_test "$HOME/$name/$name"
	w_exit 0 "$name-test-pass" test --module "$name.tests.test_$name"
	empty_stdout "$name-test-pass"
	w_exit 1 "$name-test-fail" test --module "$name.tests.test_fail"
	empty_stdout "$name-test-fail"
	grep -q 'test_fails' "$logs/$name-test-fail.err" || fail "$name: the failing test is not named on stderr"
	pass "$name: the failing run names test_fails on stderr"
	timing "v$v tests"

	local groups launcher
	groups="$(pgids "$HOME/$name")"
	launcher="$(py 'import json, sys; print(json.load(open(sys.argv[1]))["launcher"]["pid"])' "$HOME/$name/.weg/run/procs.json")"
	note "$name: procs.json records groups $groups, launcher $launcher"
	kill -KILL -- "-$launcher"
	note "$name: killed the launcher group $launcher (devbox and process-compose) with SIGKILL"
	w "$name-status-killed" status --json
	expect "$name: weg status --json after the daemon was killed exits" 0 "$rc"
	expect "$name: weg status --json running after the daemon was killed" False "$(running "$name-status-killed")"
	w_ok "$name-stop" stop
	pass "$name: weg stop exits 0 with the daemon gone"
	local g
	for g in $groups; do
		if alive "$g"; then fail "$name: group $g is still alive after weg stop"; fi
	done
	pass "$name: none of the recorded groups is alive after weg stop"

	cd "$HOME"
	rm -rf "${HOME:?}/$name"
	tidy "$name"
	timing "v$v status, stop and clean-up"
}

# (1) weg doctor reports devbox, uv and nix missing. doctor needs a
# project, so it runs in one written without building anything, which is
# removed afterwards.
cd "$HOME"
w_ok probe-new new probe --frappe 16 --no-sync --yes
cd "$HOME/probe"
w doctor doctor --json
expect "doctor: weg doctor --json in a project with no toolchain exits" 1 "$rc"
for tool in nix devbox uv; do
	grep -A1 "\"name\": \"$tool\"" "$logs/doctor.out" | grep -q '"ok": false' ||
		fail "doctor: $tool is not reported missing:"$'\n'"$(out doctor)"
	pass "doctor: $tool is reported missing"
done
cd "$HOME"
rm -rf "$HOME/probe"
[[ ! -e "$HOME/.local/share/weg" ]] || fail "doctor: weg wrote $HOME/.local/share/weg"
pass "doctor: no tool directory was written"

# (2) Without Nix weg new refuses, names the installer and writes nothing.
w new-no-nix new t16 --frappe 16 --yes
expect "no nix: weg new t16 --frappe 16 --yes exits" 3 "$rc"
nix_command="$(sed -n 's/^  \(sh <(curl .*nixos\.org\/nix\/install.*\)$/\1/p' "$logs/new-no-nix.err" | head -n 1)"
[[ -n "$nix_command" ]] || fail "no nix: weg new does not name the Nix installer:"$'\n'"$(cat "$logs/new-no-nix.err")"
pass "no nix: weg new names: $nix_command"
[[ ! -e "$HOME/t16" ]] || fail "no nix: $HOME/t16 exists"
pass "no nix: t16 is absent"
[[ ! -e "$tools" ]] || fail "no nix: weg installed tools before refusing"
pass "no nix: nothing is installed in $tools"

# (3) The exact command weg printed installs Nix, as the user, in bash,
# which its process substitution needs.
bash -c "$nix_command" </dev/null >"$logs/nix-install.log" 2>&1 ||
	fail "nix: the printed installer command failed:"$'\n'"$(tail -n 30 "$logs/nix-install.log")"
[[ -x "$nix_bin/nix" ]] || fail "nix: $nix_bin/nix is missing after the install"
pass "nix: the printed command installed $("$nix_bin/nix" --version)"
note "nix: shell files naming nix after the install: $(grep -l nix "$HOME/.profile" "$HOME/.bash_profile" "$HOME/.bash_login" "$HOME/.bashrc" 2>/dev/null | tr '\n' ' ')"
timing "nix install"

# (4) to (9): an app on Frappe 16.
app_project t16 16

# (10) A bench on Frappe 16 with an app made by weg new linked into it.
cd "$HOME"
lap=$SECONDS
w b16-new new b16 --bench --frappe 16 --yes
[[ $rc -eq 0 ]] || fail "b16: weg new b16 --bench --frappe 16 --yes exited $rc:"$'\n'"$(tail -n 60 "$logs/b16-new.err")"
pass "b16: weg new b16 --bench --frappe 16 --yes built the bench ($(grep -c '^==> ' "$logs/b16-new.err") steps)"
timing "v16 bench build"
empty_stdout b16-new
bench="$HOME/b16"
mkdir -p "$HOME/src"
cd "$HOME/src"
w_ok tb-new new tb --frappe 16 --no-sync
empty_stdout tb-new
cd "$HOME/b16"
w_ok b16-add add tb --path ../src/tb
w_ok b16-install site install-app b16.localhost tb
expect "b16: tb is linked into the bench" "$HOME/src/tb" "$(readlink -f "$bench/apps/tb")"
w_ok b16-apps py -c 'print(" ".join(frappe.get_installed_apps()))'
expect "b16: apps on b16.localhost" "frappe tb" "$(out b16-apps)"
no_steps b16-second-sync
w_ok b16-start start
w_ok b16-status status --json
expect "b16: weg status --json running" True "$(running b16-status)"
wait_web b16 b16.localhost
doc_round_trip b16
write_fail_test "$HOME/src/tb/tb"
w_exit 0 b16-test-pass test --app tb --module tb.tests.test_tb
empty_stdout b16-test-pass
w_exit 1 b16-test-fail test --app tb --module tb.tests.test_fail
empty_stdout b16-test-fail
groups="$(pgids "$HOME/b16")"
w_ok b16-stop stop
for g in $groups; do
	if alive "$g"; then fail "b16: group $g is still alive after weg stop"; fi
done
pass "b16: weg stop stopped every recorded group"
cd "$HOME"
rm -rf "${HOME:?}/b16" "${HOME:?}/src"
tidy b16
timing "v16 bench checks and clean-up"

# (11) An app on Frappe 15.
app_project t15 15

# (12) A bench an older weg kept directly in .weg/ is refused.
mkdir -p "$HOME/old/old_app" "$HOME/old/.weg/apps"
printf '%s\n' '[project]' 'name = "old-app"' 'version = "0.0.1"' >"$HOME/old/pyproject.toml"
printf '%s\n' 'app_name = "old_app"' >"$HOME/old/old_app/hooks.py"
printf '%s\n' '[frappe]' 'version = "15"' >"$HOME/old/.weg/weg.toml"
cd "$HOME/old"
w_exit 2 old-sync sync --json
empty_stdout old-sync
grep -q '"code": "old_layout"' "$logs/old-sync.err" || fail "old layout: no old_layout code:"$'\n'"$(cat "$logs/old-sync.err")"
pass "old layout: the error's code is old_layout"
grep -q "Run \`weg init\` in" "$logs/old-sync.err" || fail "old layout: the error does not name weg init"
pass "old layout: the error names weg init"
[[ ! -e "$HOME/old/.weg/bench" ]] || fail "old layout: .weg/bench was created"
pass "old layout: nothing was built"
cd "$HOME"
rm -rf "${HOME:?}/old"

echo "new-run: PASS ($checks checks)"
