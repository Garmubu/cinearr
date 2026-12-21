#!/usr/bin/env bash
# Builds the folder of the Cinearr player for the Windows installer:
#
#   packaging/player/fetch.sh OUTPUT_FOLDER
#
# mpv and uosc are downloaded at the versions of versions.env; a file whose
# SHA-256 differs stops the build. Needs curl, 7z and sha256sum.
set -euo pipefail
out=${1:?usage: fetch.sh OUTPUT_FOLDER}
here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=versions.env
source "${VERSIONS:-$here/versions.env}"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fetch() { # file sha256 urls…
	local file=$1 sha=$2 url got
	shift 2
	for url in "$@"; do
		if ! curl -fsSL --retry 3 --max-time 600 -o "$tmp/$file" "$url"; then
			echo "$file is not available at $url" >&2
			continue
		fi
		got=$(sha256sum "$tmp/$file" | cut -d' ' -f1)
		if [ "$got" = "$sha" ]; then
			echo "$file: SHA-256 verified ($url)"
			return
		fi
		echo "::error::$file from $url has the SHA-256 $got, not $sha" >&2
		exit 1
	done
	echo "::error::$file is no longer available: choose another version in packaging/player/versions.env" >&2
	exit 1
}
read -ra mpv_urls <<< "$MPV_URLS"
read -ra uosc_urls <<< "$UOSC_URLS"
fetch "$MPV_FILE" "$MPV_SHA256" "${mpv_urls[@]}"
fetch "$UOSC_FILE" "$UOSC_SHA256" "${uosc_urls[@]}"
(cd "$tmp" && 7z x -y -ompv "$MPV_FILE" > /dev/null && 7z x -y -ouosc "$UOSC_FILE" > /dev/null)

rm -rf "$out"
mkdir -p "$out/mpv"
cp "$tmp/mpv/mpv.exe" "$out/cinearr-player.exe"
cp "$tmp/mpv/d3dcompiler_43.dll" "$out/"
cp "$tmp/mpv/mpv/fonts.conf" "$out/mpv/"
cp -r "$here/config" "$out/config"
cp -r "$tmp/uosc/fonts" "$out/config/fonts"
cp -r "$tmp/uosc/scripts/uosc" "$out/config/scripts/uosc"
# the helper of uosc (subtitle downloads and updates) is not installed
rm -rf "$out/config/scripts/uosc/bin"
cp "$here/README.txt" "$here/LICENSE-uosc.txt" "$out/"
cp "$here/../../LICENSE" "$out/LICENSE-mpv.txt"
du -sh "$out"
