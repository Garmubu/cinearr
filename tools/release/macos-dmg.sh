#!/usr/bin/env bash
# Builds the disk images of macOS, on macOS:
#
#   tools/release/macos-dmg.sh VERSION OUTPUT_FOLDER [arm64|amd64…]
#
# For each processor: Cinearr.app of dist/macos-*.app.tar (package.sh), the
# Cinearr player inside it (packaging/player/fetch.sh), the ad hoc signature,
# then the disk image, which is mounted to try the player it holds: it must
# start, answer and show its menus. The Intel player is tried with Rosetta
# when this machine has it.
set -euo pipefail
version=${1:?usage: macos-dmg.sh VERSION OUTPUT_FOLDER [arm64|amd64…]}
out=${2:?usage: macos-dmg.sh VERSION OUTPUT_FOLDER [arm64|amd64…]}
shift 2
cd "$(dirname "$0")/../.."
mkdir -p "$out"
work=$(mktemp -d)
mounted=
trap '[ -z "$mounted" ] || hdiutil detach -quiet -force "$mounted" || true; rm -rf "$work"' EXIT

sign() { # quiet, unless it fails
	codesign --force --sign - --timestamp=none "$1" 2> "$work/sign.log" || { cat "$work/sign.log" >&2; exit 1; }
}

[ $# -gt 0 ] || set -- arm64 amd64
for arch in "$@"; do
	label=apple-silicon
	[ "$arch" = arm64 ] || label=intel
	stage="$work/$arch"
	mkdir -p "$stage"
	tar -xf "dist/macos-$arch.app.tar" -C "$stage"
	app="$stage/Cinearr.app"
	player="$app/Contents/Helpers/Cinearr Player.app"
	mkdir -p "$app/Contents/Helpers"
	packaging/player/fetch.sh "$player" "macos-$arch"

	# from the inside to the outside: libraries, player, Cinearr
	while IFS= read -r lib; do sign "$lib"; done < <(find "$player/Contents" -name '*.dylib' -type f)
	sign "$player"
	sign "$app"
	codesign --verify --deep --strict "$app"

	ln -s /Applications "$stage/Applications"
	dmg="$out/Cinearr-$version-macos-$label.dmg"
	hdiutil create -quiet -volname "Cinearr $version" -srcfolder "$stage" -ov -format UDZO "$dmg"
	rm -rf "$stage"
	ls -l "$dmg"

	mounted="$work/image"
	mkdir -p "$mounted"
	hdiutil attach -quiet -nobrowse -readonly -mountpoint "$mounted" "$dmg"
	engine="$mounted/Cinearr.app/Contents/Helpers/Cinearr Player.app/Contents/MacOS/cinearr-player"
	if [ "$arch" = arm64 ] && [ "$(uname -m)" != arm64 ] || [ "$arch" = amd64 ] && ! arch -x86_64 /usr/bin/true 2>/dev/null; then
		echo "::notice::The $label player was not tried: this machine cannot run it."
	else
		"$engine" --no-config --version | head -n 1
		"$mounted/Cinearr.app/Contents/MacOS/cinearr" -version
		CINEARR_TEST_PLAYER="$engine" go test -count=1 -v -run TestInstalledPlayer ./internal/player ./internal/app
	fi
	hdiutil detach -quiet "$mounted"
	mounted=
done
