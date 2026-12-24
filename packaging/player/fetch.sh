#!/usr/bin/env bash
# Builds the folder of the Cinearr player:
#
#   packaging/player/fetch.sh OUTPUT_FOLDER [windows|linux|macos-arm64|macos-amd64]
#
#   windows      the folder player\ of the installer (the default)
#   linux        the folder player/ of the archives: no engine, the player
#                starts the mpv of the distribution
#   macos-*      the application "Cinearr Player.app", not signed
#
# mpv and uosc are downloaded at the versions of versions.env; a file whose
# SHA-256 differs stops the build. Needs curl, unzip or 7z, and
# 7z for the engine of Windows.
set -euo pipefail
out=${1:?usage: fetch.sh OUTPUT_FOLDER [windows|linux|macos-arm64|macos-amd64]}
system=${2:-windows}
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
		got=$( (sha256sum "$tmp/$file" 2>/dev/null || shasum -a 256 "$tmp/$file") | cut -d' ' -f1)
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

unzipped() { # archive, in the current folder
	if command -v unzip > /dev/null; then unzip -q "$1"; else 7z x -y "$1" > /dev/null; fi
}

# engine FILE SHA256 URLS: downloads mpv
engine() {
	local urls
	read -ra urls <<< "$3"
	fetch "$1" "$2" "${urls[@]}"
}

# config FOLDER: the configuration, with uosc
config() {
	local urls
	read -ra urls <<< "$UOSC_URLS"
	fetch "$UOSC_FILE" "$UOSC_SHA256" "${urls[@]}"
	mkdir "$tmp/uosc"
	(cd "$tmp/uosc" && unzipped "../$UOSC_FILE")
	cp -r "$here/config" "$1"
	cp -r "$tmp/uosc/fonts" "$1/fonts"
	cp -r "$tmp/uosc/scripts/uosc" "$1/scripts/uosc"
	# the helper of uosc (subtitle downloads and updates) is not installed
	rm -rf "$1/scripts/uosc/bin"
}

rm -rf "$out"
case "$system" in
windows)
	engine "$MPV_FILE" "$MPV_SHA256" "$MPV_URLS"
	(cd "$tmp" && 7z x -y -ompv "$MPV_FILE" > /dev/null)
	mkdir -p "$out/mpv"
	cp "$tmp/mpv/mpv.exe" "$out/cinearr-player.exe"
	cp "$tmp/mpv/d3dcompiler_43.dll" "$out/"
	cp "$tmp/mpv/mpv/fonts.conf" "$out/mpv/"
	config "$out/config"
	docs=$out
	cp "$here/../../LICENSE" "$docs/LICENSE-mpv.txt"
	;;
linux)
	mkdir -p "$out"
	cp "$here/cinearr-player.sh" "$out/cinearr-player"
	chmod +x "$out/cinearr-player"
	config "$out/config"
	docs=$out
	;;
macos-arm64 | macos-amd64)
	if [ "$system" = macos-arm64 ]; then
		engine "$MPV_MACOS_ARM64_FILE" "$MPV_MACOS_ARM64_SHA256" "$MPV_MACOS_ARM64_URLS"
		archive=$MPV_MACOS_ARM64_FILE
	else
		engine "$MPV_MACOS_AMD64_FILE" "$MPV_MACOS_AMD64_SHA256" "$MPV_MACOS_AMD64_URLS"
		archive=$MPV_MACOS_AMD64_FILE
	fi
	mkdir "$tmp/mpv"
	(cd "$tmp/mpv" && unzipped "../$archive" && tar -xzf mpv.tar.gz 2>/dev/null)
	from="$tmp/mpv/mpv.app/Contents"
	to="$out/Contents"
	mkdir -p "$to/MacOS" "$to/Resources"
	# an application of its own, that opens no file of the Finder
	cp "$here/Info-macos.plist" "$to/Info.plist"
	cp "$here/../icons/cinearr.icns" "$to/Resources/cinearr.icns"
	cp "$from/MacOS/mpv" "$to/MacOS/cinearr-player"
	cp -R "$from/MacOS/lib" "$to/MacOS/lib"
	cp -R "$from/Frameworks" "$to/Frameworks"
	cp -R "$from/Resources/vulkan" "$to/Resources/vulkan"
	find "$out" -name '.*' -type f -delete
	config "$to/Resources/config"
	docs="$to/Resources"
	cp "$here/../../LICENSE" "$docs/LICENSE-mpv.txt"
	;;
*)
	echo "unknown system: $system" >&2
	exit 2
	;;
esac
cp "$here/README.txt" "$here/LICENSE-uosc.txt" "$docs/"
if [ "$system" = linux ]; then
	# what install.sh, update.sh and uninstall.sh put there and take away
	(cd "$out" && find . -type f ! -name files.txt | sed 's|^\./||' | sort > files.txt)
fi
du -sh "$out"
