#!/usr/bin/env bash
# Builds, runs and changes the Frappe version of a weg bench in one
# disposable container, the way a developer's machine does it: weg itself
# builds the bench through devbox, and MariaDB and Redis run inside the
# container under the bench's process-compose.
#
# Usage: scripts/real-frappe-bench.sh [weg-binary]
#
# Without a binary it builds one with CGO off, so run it in the dev shell:
#   nix develop -c scripts/real-frappe-bench.sh
# The binary runs inside the container, so it must be static.
#
# The container is debian:bookworm-slim with nix (single user) and devbox
# for a user named weg; MariaDB refuses to run as root. The checks run in
# scripts/real-frappe/bench-run.sh, inside the container: a v15 bench with
# ERPNext and seeded records, a second sync that plans nothing, the default
# site, a site removed from weg.toml kept and then dropped explicitly, start
# and stop with the daemon killed and its socket removed while a second
# bench runs, the change to Frappe 16 interrupted twice during migrate and
# rerun to completion, and the documented way back to Frappe 15.
#
# The project is named wegv2-bench-<random> and has no published ports. On
# exit it is removed with its volumes, and so is the base image when the run
# pulled it. The run does not start when /home has less than 12 GB free, and
# it kills its container and stops when /home falls under 6 GB while it
# runs; it reports the least free space it saw.
set -euo pipefail

usage() {
	sed -n '7,11s/^# \{0,1\}//p' "${BASH_SOURCE[0]}" >&2
	exit 2
}

[[ $# -le 1 ]] || usage
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
binary=""
if [[ $# -eq 1 ]]; then
	binary="$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"
	[[ -x "$binary" ]] || { echo "real-frappe-bench: $1 is not an executable file" >&2; exit 2; }
fi
cd "$root"

compose=scripts/real-frappe/bench-compose.yml
base_image=debian:bookworm-slim
project="wegv2-bench-$(od -An -N4 -tx1 /dev/urandom | tr -d ' \n')"
min_free_kb=$((12 * 1024 * 1024))
floor_kb=$((6 * 1024 * 1024))

# shellcheck source=scripts/real-frappe/dc.sh
source scripts/real-frappe/dc.sh

free_kb() {
	df -Pk /home | awk 'NR == 2 { print $4 }'
}

if [[ "$(free_kb)" -lt "$min_free_kb" ]]; then
	echo "real-frappe-bench: /home has $(df -Ph /home | awk 'NR == 2 { print $4 }') free, under 12 GB; not starting" >&2
	exit 1
fi

if docker compose ls -a -q | grep -qx "$project" ||
	[[ -n "$(docker ps -aq --filter "label=com.docker.compose.project=$project")" ]] ||
	[[ -n "$(docker volume ls -q --filter "label=com.docker.compose.project=$project")" ]]; then
	echo "real-frappe-bench: docker compose project $project already exists; refusing to touch it" >&2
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
	# A failed run shows what clean-up did; a passing one ends with its
	# PASS line. Output goes to descriptor 2 itself: reopening /dev/stderr
	# would truncate a log file that stderr points at.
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

started=$SECONDS
echo "real-frappe-bench: starting $project ($base_image) with $(df -Ph /home | awk 'NR == 2 { print $4 }') free on /home" >&2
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
		# A reading that is not a number is skipped, and the floor counts
		# only when two readings in a row are under it.
		[[ "$now" =~ ^[0-9]+$ ]] || continue
		[[ "$now" -ge "$(cat "$lowest")" ]] || echo "$now" >"$lowest"
		if [[ "$now" -ge "$floor_kb" ]]; then
			low=0
			continue
		fi
		low=$((low + 1))
		if [[ $low -ge 2 ]]; then
			echo "real-frappe-bench: /home has ${now} KB free, under 6 GB; killing $project" >&2
			dc kill >/dev/null 2>&1 || true
			kill -TERM "$1" 2>/dev/null || true
			return
		fi
	done
}
watch_disk $$ &
watcher=$!

# The machine: the packages weg and nix need, the user, devbox, and weg.
dc exec -T bench bash -euo pipefail -c '
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq --no-install-recommends curl xz-utils git ca-certificates procps >/dev/null
useradd -M -d /home/weg -s /bin/bash weg
chown weg:weg /home/weg /home/weg/.cache /nix
curl -fsSL https://get.jetify.com/devbox -o /tmp/devbox-install.sh
bash /tmp/devbox-install.sh -f >/dev/null
chmod 755 /usr/local/bin/devbox
' >&2
dc cp "$binary" bench:/usr/local/bin/weg >&2
dc cp scripts/real-frappe/bench-run.sh bench:/tmp/bench-run.sh >&2
dc exec -T bench chmod 755 /usr/local/bin/weg /tmp/bench-run.sh

# as_weg runs a command in the container as the user weg, with nix on PATH
# and no global git config.
as_weg() {
	dc exec -T -u weg -w /home/weg -e HOME=/home/weg -e USER=weg \
		-e PATH=/home/weg/.nix-profile/bin:/usr/local/bin:/usr/bin:/bin \
		-e GIT_CONFIG_GLOBAL=/dev/null bench "$@"
}

# Single-user nix without its sandbox, which needs namespaces the container
# does not grant.
as_weg bash -euo pipefail -c '
mkdir -p ~/.config/nix
printf "%s\n" "sandbox = false" "experimental-features = nix-command flakes" >~/.config/nix/nix.conf
curl -fsSL https://nixos.org/nix/install -o /tmp/nix-install.sh
sh /tmp/nix-install.sh --no-daemon --no-modify-profile >/tmp/nix-install.log 2>&1 || { tail -n 30 /tmp/nix-install.log; exit 1; }
' >&2
echo "real-frappe-bench: machine ready after $((SECONDS - started))s: $(as_weg nix --version), devbox launcher, $(as_weg weg --version)" >&2

rc=0
as_weg bash /tmp/bench-run.sh || rc=$?
least="$(awk '{ printf "%.1f GB", $1 / 1024 / 1024 }' "$lowest")"
[[ $rc -eq 0 ]] || { echo "real-frappe-bench: FAIL after $((SECONDS - started))s; least free on /home: $least" >&2; exit "$rc"; }
echo "real-frappe-bench: PASS in $((SECONDS - started))s; least free on /home: $least"
