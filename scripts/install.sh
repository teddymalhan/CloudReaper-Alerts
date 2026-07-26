#!/bin/sh
set -eu

repo="teddymalhan/CloudReaper-Alerts"
release_base="https://github.com/${repo}/releases/download"

fail() {
	printf '%s\n' "$*" >&2
	exit 1
}

case "$(uname -s)" in
	Darwin) os="darwin" ;;
	Linux) os="linux" ;;
	*) fail "Unsupported platform. CloudReaper install.sh supports macOS and Linux only." ;;
esac

case "$(uname -m)" in
	x86_64|amd64) arch="amd64" ;;
	arm64|aarch64) arch="arm64" ;;
	*) fail "Unsupported architecture: $(uname -m)." ;;
esac

if [ ! -r /dev/tty ] || [ ! -w /dev/tty ]; then
	fail "No controlling terminal is available. For automation, use cloudreaper install --slack-bot-token TOKEN --slack-channel-id CHANNEL_ID."
fi

command -v curl >/dev/null 2>&1 || fail "curl is required to download CloudReaper."
command -v tar >/dev/null 2>&1 || fail "tar is required to extract CloudReaper."
command -v mktemp >/dev/null 2>&1 || fail "mktemp is required to install CloudReaper."

if [ -n "${CLOUDREAPER_VERSION:-}" ]; then
	tag="$CLOUDREAPER_VERSION"
else
	latest_url=$(curl -fsSL -o /dev/null -w '%{url_effective}' "https://github.com/${repo}/releases/latest") || fail "Could not resolve the latest CloudReaper release. Set CLOUDREAPER_VERSION=vX.Y.Z to target a published release."
	tag=${latest_url##*/}
fi

case "$tag" in
	v?*) ;;
	*) fail "Invalid release tag: $tag. Set CLOUDREAPER_VERSION to a vX.Y.Z release tag." ;;
esac

version=${tag#v}
archive="CloudReaper-Alerts_cloudreaper_${version}_${os}_${arch}.tar.gz"
install_dir=${CLOUDREAPER_INSTALL_DIR:-"$HOME/.local/bin"}
tmpdir=$(mktemp -d "${TMPDIR:-/tmp}/cloudreaper.XXXXXX") || fail "Could not create a temporary directory."
trap 'rm -rf "$tmpdir"' 0 HUP INT TERM

printf 'Downloading CloudReaper %s for %s/%s...\n' "$tag" "$os" "$arch"
curl -fsSL "${release_base}/${tag}/${archive}" -o "$tmpdir/$archive" || fail "Could not download ${archive}."
curl -fsSL "${release_base}/${tag}/checksums.txt" -o "$tmpdir/checksums.txt" || fail "Could not download checksums.txt."

expected_sha=$(awk -v file="$archive" '$2 == file || $2 == "*" file { print $1; exit }' "$tmpdir/checksums.txt")
[ -n "$expected_sha" ] || fail "No SHA-256 checksum found for ${archive}."
printf '%s  %s\n' "$expected_sha" "$archive" > "$tmpdir/checksum"

case "$os" in
	Darwin)
		command -v shasum >/dev/null 2>&1 || fail "shasum is required to verify the download."
		(cd "$tmpdir" && shasum -a 256 -c checksum) || fail "SHA-256 verification failed for ${archive}."
		;;
	Linux)
		command -v sha256sum >/dev/null 2>&1 || fail "sha256sum is required to verify the download."
		(cd "$tmpdir" && sha256sum -c checksum) || fail "SHA-256 verification failed for ${archive}."
		;;
esac

tar -xzf "$tmpdir/$archive" -C "$tmpdir" cloudreaper || fail "Archive did not contain the cloudreaper binary."
mkdir -p "$install_dir"
mv "$tmpdir/cloudreaper" "$install_dir/cloudreaper"
chmod 755 "$install_dir/cloudreaper"

case ":${PATH:-}:" in
	*":${install_dir}:"*) ;;
	*)
		printf 'Installed to %s. Add it to your PATH with:\n  export PATH="%s:$PATH"\n' "$install_dir" "$install_dir"
		;;
esac

exec "$install_dir/cloudreaper" onboard </dev/tty >/dev/tty 2>&1
