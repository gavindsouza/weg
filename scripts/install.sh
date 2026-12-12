#!/bin/sh
# Install weg from a GitHub release.
#
#   curl -fsSL https://raw.githubusercontent.com/gavindsouza/weg/main/scripts/install.sh | sh
#
# The archive is checked against the release's sha256 checksums before
# anything is extracted or installed; a mismatch installs nothing. When gh
# is on PATH, the archive's build provenance attestation is verified too
# (docs/adr/0018-attest-release-checksums.md). The script never asks for
# root and never edits a shell startup file.
#
# Variables:
#   WEG_VERSION         release to install, v0.1.0 or 0.1.0 (default: latest)
#   WEG_INSTALL_DIR     where weg goes (default: $HOME/.local/bin)
#   WEG_NO_ATTESTATION  set to skip the attestation check even when gh exists
#   WEG_RELEASES_URL    releases base URL, for testing; must be https://
set -eu

repo=gavindsouza/weg
base=${WEG_RELEASES_URL:-https://github.com/$repo/releases}
base=${base%/}
dir=${WEG_INSTALL_DIR:-${HOME:?HOME is not set}/.local/bin}

say() { printf '%s\n' "$*" >&2; }
die() {
	say "weg install: $*"
	exit 1
}

case $base in
https://*) ;;
*) die "refusing $base: the releases URL must start with https://" ;;
esac

os=$(uname -s)
arch=$(uname -m)
case $os in
Linux) os=linux ;;
Darwin) os=darwin ;;
esac
case $arch in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
esac
case $os/$arch in
linux/amd64 | linux/arm64 | darwin/arm64) ;;
*) die "unsupported platform $os/$arch: weg ships builds for linux amd64, linux arm64 and macOS arm64; build from source with go install github.com/gavindsouza/weg@latest" ;;
esac

if command -v curl >/dev/null 2>&1; then
	fetcher=curl
elif command -v wget >/dev/null 2>&1; then
	fetcher=wget
else
	die "neither curl nor wget found: one is needed to download weg"
fi

if command -v sha256sum >/dev/null 2>&1; then
	sha256() { sha256sum "$1" | awk '{print $1}'; }
elif command -v shasum >/dev/null 2>&1; then
	sha256() { shasum -a 256 "$1" | awk '{print $1}'; }
else
	die "neither sha256sum nor shasum found: the download cannot be verified, nothing was installed"
fi

# fetch URL FILE downloads URL to FILE. curl refuses any request or
# redirect that is not HTTPS. wget cannot: its --https-only applies to
# recursive downloads only, so it follows an https-to-http redirect. On
# that path the attestation check, when gh is present, is what proves
# where the archive came from; the checksum, fetched the same way, only
# proves an intact download.
fetch() {
	if [ "$fetcher" = curl ]; then
		curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSL -o "$2" "$1"
	else
		wget --https-only -q -O "$2" "$1"
	fi
}

# fetch_optional URL FILE is fetch, but a missing file (404) is not an
# error: it returns 1 and leaves no FILE behind.
fetch_optional() {
	if [ "$fetcher" = wget ]; then
		wget --https-only -q -O "$2" "$1" && return 0
		rm -f "$2"
		return 1
	fi
	code=$(curl --proto '=https' --proto-redir '=https' --tlsv1.2 -sSL -o "$2" -w '%{http_code}' "$1") ||
		die "download failed: $1"
	case $code in
	200) return 0 ;;
	404)
		rm -f "$2"
		return 1
		;;
	*) die "download failed: $1 answered HTTP $code" ;;
	esac
}

# latest_tag prints the tag the releases' latest URL redirects to.
latest_tag() {
	if [ "$fetcher" = curl ]; then
		url=$(curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSLI -o /dev/null -w '%{url_effective}' "$base/latest") ||
			die "cannot reach $base/latest"
	else
		url=$(wget --https-only -q -S --spider --max-redirect=0 "$base/latest" 2>&1 |
			awk 'tolower($1) == "location:" {print $2}' | tr -d '\r') || true
	fi
	case $url in
	*/tag/?*) printf '%s\n' "${url##*/tag/}" ;;
	*) die "cannot find the latest release under $base" ;;
	esac
}

if [ -n "${WEG_VERSION:-}" ] && [ "$WEG_VERSION" != latest ]; then
	tag=v${WEG_VERSION#v}
else
	tag=$(latest_tag)
fi
version=${tag#v}
case $version in
'' | *[!0-9A-Za-z.+-]*) die "not a release version: $tag" ;;
esac

archive=weg_${version}_${os}_${arch}.tar.gz
sums=weg_${version}_checksums.txt
bundle=weg_${version}_attestation.sigstore.json
download=$base/download/$tag

tmp=$(mktemp -d "${TMPDIR:-/tmp}/weg-install.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
trap 'rm -rf "$tmp"; exit 130' INT
trap 'rm -rf "$tmp"; exit 143' TERM

say "Downloading weg $tag for $os/$arch"
fetch "$download/$archive" "$tmp/$archive" || die "download failed: $download/$archive"
fetch "$download/$sums" "$tmp/$sums" || die "download failed: $download/$sums"
have_bundle=false
if fetch_optional "$download/$bundle" "$tmp/$bundle"; then
	have_bundle=true
fi

want=$(awk -v f="$archive" '$2 == f || $2 == "*" f {print $1; exit}' "$tmp/$sums")
got=$(sha256 "$tmp/$archive")
if [ -z "$want" ] || [ "$want" != "$got" ]; then
	die "checksum mismatch for $archive: nothing was installed"
fi
say "Checksum verified: $archive"

if [ -z "${WEG_NO_ATTESTATION:-}" ] && command -v gh >/dev/null 2>&1; then
	set -- attestation verify "$tmp/$archive" --repo "$repo" \
		--signer-workflow "$repo/.github/workflows/release.yml" \
		--source-ref "refs/tags/$tag" --deny-self-hosted-runners
	if [ "$have_bundle" = true ]; then
		set -- "$@" --bundle "$tmp/$bundle"
	fi
	gh "$@" >&2 || die "attestation verification failed for $archive: nothing was installed"
	say "Attestation verified: built by $repo's release workflow from $tag"
else
	say "attestation not checked: gh not found (or WEG_NO_ATTESTATION is set); the checksum proves an intact download, not its origin"
fi

mkdir "$tmp/x"
tar -xzf "$tmp/$archive" -C "$tmp/x" weg || die "cannot extract weg from $archive"
[ -f "$tmp/x/weg" ] || die "$archive holds no weg binary"

mkdir -p "$dir" || die "cannot create $dir"
new=$dir/.weg.new.$$
cp "$tmp/x/weg" "$new" || die "cannot write to $dir"
chmod 755 "$new"
mv -f "$new" "$dir/weg" || {
	rm -f "$new"
	die "cannot install $dir/weg"
}
say "Installed $dir/weg"
"$dir/weg" version >&2 || die "$dir/weg was installed but does not run"

case :$PATH: in
*:"$dir":*) ;;
*) printf "Add weg to your PATH: export PATH=\"%s:\$PATH\"\n" "$dir" >&2 ;;
esac
