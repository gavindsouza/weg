#!/usr/bin/env bash
# Runs internal/creds/livetest against a throwaway gnome-keyring, then
# against a Secret Service that never answers, each on a private D-Bus
# session this script starts. HOME and the XDG directories point into a temp
# dir, the desktop session bus is never used, and every process the script
# starts is stopped by the pid it recorded. docs/adr/0017 has the recipe.
#
# Run from anywhere in the repository:
#   nix shell nixpkgs#dbus nixpkgs#gnome-keyring -c nix develop -c bash scripts/secret-service-test.sh
set -euo pipefail

# record and stop keep the pid lists the final check and the exit trap read.
record() { echo "$1" >>"$WSS_DIR/pids"; }

stop() {
	kill "$1" 2>/dev/null || true
	wait "$1" 2>/dev/null || true
	for _ in $(seq 50); do
		kill -0 "$1" 2>/dev/null || break
		sleep 0.1
	done
	echo "$1" >>"$WSS_DIR/stopped"
}

owned() {
	dbus-send --session --print-reply --dest=org.freedesktop.DBus /org/freedesktop/DBus \
		org.freedesktop.DBus.NameHasOwner string:org.freedesktop.secrets 2>/dev/null | grep -q 'boolean true'
}

wait_owned() {
	for _ in $(seq 50); do
		owned && return 0
		sleep 0.1
	done
	return 1
}

# owner_pid prints the pid the bus reports for the owner of
# org.freedesktop.secrets.
owner_pid() {
	dbus-send --session --print-reply --dest=org.freedesktop.DBus /org/freedesktop/DBus \
		org.freedesktop.DBus.GetConnectionUnixProcessID string:org.freedesktop.secrets 2>/dev/null |
		awk '/uint32/ { print $2 }'
}

# keyring_session runs inside the first private session: gnome-keyring,
# unlocked with a throwaway password, then the real Secret Service test.
# gnome-keyring 50 creates and unlocks the login keyring under --login but
# owns org.freedesktop.secrets only once --start reaches it, so --start
# follows when the name is still unowned. The bus must then name the pid
# recorded here as the owner.
keyring_session() {
	echo "== private bus: $DBUS_SESSION_BUS_ADDRESS"
	printf testpw | gnome-keyring-daemon --foreground --login --components=secrets >"$WSS_DIR/gk.log" 2>&1 &
	local gk=$!
	record "$gk"
	if ! wait_owned; then
		echo "== gnome-keyring --foreground --login left org.freedesktop.secrets unowned; running --start"
		gnome-keyring-daemon --start --components=secrets >>"$WSS_DIR/gk.log" 2>&1 || true
		wait_owned || {
			echo "gnome-keyring did not own org.freedesktop.secrets; log:" >&2
			cat "$WSS_DIR/gk.log" >&2
			stop "$gk"
			return 1
		}
	fi
	local owner
	owner=$(owner_pid)
	if [ "$owner" != "$gk" ]; then
		echo "org.freedesktop.secrets is owned by pid ${owner:-unknown}, not the recorded $gk" >&2
		stop "$gk"
		return 1
	fi
	echo "== gnome-keyring owns org.freedesktop.secrets (pid $gk, confirmed by the bus)"
	export WEG_TEST_SECRET_SERVICE="$DBUS_SESSION_BUS_ADDRESS"
	local rc=0
	go test -count=1 -run TestRealSecretService -v ./internal/creds/livetest/ || rc=$?
	stop "$gk"
	echo "== stopped gnome-keyring (pid $gk)"
	return "$rc"
}

# stall_session runs inside the second private session: the stub that owns
# org.freedesktop.secrets and never answers, then the probe limit test.
stall_session() {
	echo "== private bus: $DBUS_SESSION_BUS_ADDRESS"
	"$WSS_DIR/stall" 2>"$WSS_DIR/stall.log" &
	local st=$!
	record "$st"
	if ! wait_owned || [ "$(owner_pid)" != "$st" ]; then
		echo "the stall stub (pid $st) did not own org.freedesktop.secrets; log:" >&2
		cat "$WSS_DIR/stall.log" >&2
		stop "$st"
		return 1
	fi
	echo "== stall stub owns org.freedesktop.secrets (pid $st, confirmed by the bus)"
	export WEG_TEST_SECRET_SERVICE="$DBUS_SESSION_BUS_ADDRESS" WEG_TEST_STALLED_SECRET_SERVICE=1
	local rc=0
	go test -count=1 -run TestStalledSecretServiceProbeLimit -v ./internal/creds/livetest/ || rc=$?
	stop "$st"
	echo "== stopped the stall stub (pid $st)"
	return "$rc"
}

case "${1:-}" in
keyring-session)
	keyring_session
	exit
	;;
stall-session)
	stall_session
	exit
	;;
"") ;;
*)
	echo "usage: $0" >&2
	exit 2
	;;
esac

for tool in dbus-run-session dbus-send gnome-keyring-daemon go; do
	command -v "$tool" >/dev/null || {
		echo "missing $tool; run: nix shell nixpkgs#dbus nixpkgs#gnome-keyring -c nix develop -c bash $0" >&2
		exit 1
	}
done

cd "$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
self="$PWD/scripts/secret-service-test.sh"

# HOME moves below; keep the caller's Go caches and never reach the network.
GOMODCACHE=$(go env GOMODCACHE)
GOCACHE=$(go env GOCACHE)
GOPATH=$(go env GOPATH)
export GOMODCACHE GOCACHE GOPATH GOPROXY=off GOTOOLCHAIN=local

# gnome-keyring binds a unix socket under XDG_RUNTIME_DIR, so the path must
# stay well under the 108-byte socket path limit.
d=$(mktemp -d "${TMPDIR:-/tmp}/wss.XXXXXX")
export WSS_DIR="$d"
: >"$d/pids"
: >"$d/stopped"

cleanup() {
	while read -r p; do
		grep -qx "$p" "$d/stopped" || kill "$p" 2>/dev/null || true
	done <"$d/pids"
	rm -rf "$d"
}
trap cleanup EXIT

if [ "${#d}" -gt 70 ]; then
	echo "temp dir $d is too long for gnome-keyring's control socket; set TMPDIR=/tmp" >&2
	exit 1
fi

export HOME="$d/h" XDG_CONFIG_HOME="$d/h/.config" XDG_DATA_HOME="$d/h/.local/share" \
	XDG_CACHE_HOME="$d/h/.cache" XDG_RUNTIME_DIR="$d/r"
mkdir -p "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" "$XDG_CACHE_HOME"
mkdir -m 0700 "$XDG_RUNTIME_DIR"
# A desktop keyring daemon advertises itself through these; none may leak in.
unset DBUS_SESSION_BUS_ADDRESS GNOME_KEYRING_CONTROL SSH_AUTH_SOCK DISPLAY WAYLAND_DISPLAY
echo "== temp dir $d, HOME=$HOME, XDG_RUNTIME_DIR=$XDG_RUNTIME_DIR"

real=0
dbus-run-session -- bash "$self" keyring-session || real=$?

go build -o "$d/stall" ./internal/creds/testdata/stall
stall=0
dbus-run-session -- bash "$self" stall-session || stall=$?

recorded=$(paste -sd, "$d/pids")
echo "== recorded pids: ${recorded:-none}"
left=0
if [ -n "$recorded" ] && ps -o pid,stat,args -p "$recorded"; then
	left=1
	echo "== a recorded pid is still running"
else
	echo "== no recorded pid is running"
fi

echo "secret-service-test: real Secret Service exit $real, stalled probe exit $stall, recorded pids left running: $left"
[ "$real" -eq 0 ] && [ "$stall" -eq 0 ] && [ "$left" -eq 0 ]
