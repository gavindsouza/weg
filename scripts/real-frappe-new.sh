#!/usr/bin/env bash
# Takes a bare machine from nothing to running Frappe projects the way
# docs/getting-started.md tells a user to: only git, curl and the Nix
# installer's prerequisites are on it, weg installs devbox and uv itself,
# and weg new builds every project.
#
# Usage: scripts/real-frappe-new.sh [weg-binary]
#
# Without a binary it builds one from the working tree with CGO off, so run
# it in the dev shell:
#   nix develop -c scripts/real-frappe-new.sh
# The binary runs inside the container, so it must be static.
#
# The container is debian:bookworm-slim with a user named weg; MariaDB
# refuses to run as root. The checks run in scripts/real-frappe/new-run.sh,
# inside the container, as weg with PATH=/usr/local/bin:/usr/bin:/bin: weg
# doctor reports the three tools missing, weg new refuses without Nix and
# names its installer, that exact command installs Nix, then weg new builds
# an app on Frappe 16, a bench on Frappe 16 with an app linked into it and
# an app on Frappe 15, one at a time. Each gets a second sync that plans
# nothing, start, a doc round trip, weg test passing and failing with the
# test run's exit code, and stop; the apps also get status after the
# process-compose daemon was killed. Last, a bench an older weg kept in
# .weg/ is refused with old_layout. At the end nothing outside the user's
# home, /nix and /tmp has changed since the first weg new.
#
# The project is named wegv2-new-<random> and has no published ports. On
# exit it is removed with its volumes, and so is the base image when the run
# pulled it. The run does not start when /home has less than 12 GB free, and
# it kills its container and stops when /home falls under 6 GB while it
# runs; it reports the least free space it saw.
set -euo pipefail

usage() {
	sed -n '7,12s/^# \{0,1\}//p' "${BASH_SOURCE[0]}" >&2
	exit 2
}

[[ $# -le 1 ]] || usage
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
binary=""
if [[ $# -eq 1 ]]; then
	binary="$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"
	[[ -x "$binary" ]] || { echo "real-frappe-new: $1 is not an executable file" >&2; exit 2; }
fi
cd "$root"

compose=scripts/real-frappe/new-compose.yml
base_image=debian:bookworm-slim
project="wegv2-new-$(od -An -N4 -tx1 /dev/urandom | tr -d ' \n')"
min_free_kb=$((12 * 1024 * 1024))
floor_kb=$((6 * 1024 * 1024))

case "$(uname -m)" in
x86_64) platform=linux/amd64 ;;
aarch64 | arm64) platform=linux/arm64 ;;
*) echo "real-frappe-new: no pinned tools for $(uname -m)" >&2; exit 2 ;;
esac

# shellcheck source=scripts/real-frappe/dc.sh
source scripts/real-frappe/dc.sh

free_kb() {
	df -Pk /home | awk 'NR == 2 { print $4 }'
}

if [[ "$(free_kb)" -lt "$min_free_kb" ]]; then
	echo "real-frappe-new: /home has $(df -Ph /home | awk 'NR == 2 { print $4 }') free, under 12 GB; not starting" >&2
	exit 1
fi

if docker compose ls -a -q | grep -qx "$project" ||
	[[ -n "$(docker ps -aq --filter "label=com.docker.compose.project=$project")" ]] ||
	[[ -n "$(docker volume ls -q --filter "label=com.docker.compose.project=$project")" ]]; then
	echo "real-frappe-new: docker compose project $project already exists; refusing to touch it" >&2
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
	built="$(git rev-parse --short HEAD)"
	[[ -z "$(git status --porcelain -- '*.go' go.mod go.sum)" ]] || built="$built with uncommitted Go changes"
	echo "real-frappe-new: weg built from $built" >&2
fi

# The pins weg installs from, one line per tool for this platform: name,
# version, url, sha256 of the archive and the binary's path inside it.
jq -r --arg p "$platform" \
	'to_entries[] | [.key, .value.version, .value.assets[$p].url, .value.assets[$p].sha256, .value.assets[$p].member] | join(" ")' \
	internal/toolchain/pins.json >"$tmp/pins.txt"

started=$SECONDS
echo "real-frappe-new: starting $project ($base_image) with $(df -Ph /home | awk 'NR == 2 { print $4 }') free on /home" >&2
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
			echo "real-frappe-new: /home has ${now} KB free, under 6 GB; killing $project" >&2
			dc kill >/dev/null 2>&1 || true
			kill -TERM "$1" 2>/dev/null || true
			return
		fi
	done
}
watch_disk $$ &
watcher=$!

# The machine, as root: only what docs/getting-started.md says a user must
# have. git and curl, the certificates curl needs, and xz for the Nix
# installer's archive. /nix made the user's, which is the one step of the
# single-user Nix installer that needs root (-p because the volume's mount
# point is there already); the installer itself runs as the user. sandbox = false is for the container alone: Nix's build sandbox
# needs user namespaces that docker does not grant, and a user's machine
# keeps the default. The home and its cache are mount points, which docker
# makes root's. No devbox, uv or Nix is installed here.
dc exec -T bench bash -euo pipefail -c '
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq --no-install-recommends ca-certificates curl git xz-utils >/dev/null
useradd -M -d /home/weg -s /bin/bash weg
chown weg:weg /home/weg /home/weg/.cache
mkdir -p -m 0755 /nix && chown weg /nix
install -d -o weg -g weg /home/weg/.config /home/weg/.config/nix
printf "%s\n" "sandbox = false" >/home/weg/.config/nix/nix.conf
chown weg:weg /home/weg/.config/nix/nix.conf
if command -v devbox || command -v uv || command -v nix; then
	echo "devbox, uv or nix is preinstalled" >&2
	exit 1
fi
' >&2
dc cp "$binary" bench:/usr/local/bin/weg >&2
dc cp scripts/real-frappe/new-run.sh bench:/tmp/new-run.sh >&2
dc cp "$tmp/pins.txt" bench:/tmp/pins.txt >&2
dc exec -T bench chmod 755 /usr/local/bin/weg /tmp/new-run.sh
dc exec -T bench chmod 644 /tmp/pins.txt
echo "real-frappe-new: machine ready after $((SECONDS - started))s: $(dc exec -T bench weg --version)" >&2

rc=0
dc exec -T -u weg -w /home/weg -e HOME=/home/weg -e USER=weg -e LOGNAME=weg \
	-e PATH=/usr/local/bin:/usr/bin:/bin bench bash /tmp/new-run.sh || rc=$?

# What changed outside the user's home, /nix and /tmp since the first weg
# new, seen as root, so no directory is skipped for want of permission.
if [[ $rc -eq 0 ]]; then
	changed="$(dc exec -T bench find / -xdev \
		\( -path /home/weg -o -path /nix -o -path /tmp -o -path /proc -o -path /sys -o -path /dev \) -prune \
		-o -newer /tmp/marker-first -print)" || rc=$?
	if [[ $rc -eq 0 && -n "$changed" ]]; then
		printf 'FAIL root: changed outside /home/weg, /nix and /tmp since the first weg new:\n%s\n' "$changed"
		rc=1
	elif [[ $rc -eq 0 ]]; then
		echo "ok   root: nothing outside /home/weg, /nix and /tmp changed since the first weg new (find as root)"
	fi
fi

least="$(awk '{ printf "%.1f GB", $1 / 1024 / 1024 }' "$lowest")"
[[ $rc -eq 0 ]] || { echo "real-frappe-new: FAIL after $((SECONDS - started))s; least free on /home: $least" >&2; exit "$rc"; }
echo "real-frappe-new: PASS in $((SECONDS - started))s; least free on /home: $least"
