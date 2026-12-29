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

create() { # VOLUME FOLDER IMAGE: hdiutil sometimes fails with "Resource busy"
	local i
	for i in 1 2 3; do
		hdiutil create -volname "$1" -srcfolder "$2" -ov -format UDZO "$3" >"$work/hdiutil.log" 2>&1 && return
		cat "$work/hdiutil.log" >&2
		sleep $((i * 5))
	done
	return 1
}

unmount() { # the image stays busy for a moment after the last program it ran
	local i
	for i in 1 2 3 4 5; do
		if hdiutil detach -quiet "$mounted"; then
			mounted=
			return
		fi
		sleep 2
	done
	hdiutil detach -force "$mounted"
	mounted=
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
	create "Cinearr $version" "$stage" "$dmg"
	rm -rf "$stage"
	ls -l "$dmg"

	mounted="$work/image"
	mkdir -p "$mounted"
	hdiutil attach -quiet -nobrowse -readonly -mountpoint "$mounted" "$dmg"
	for f in LICENSE THIRD-PARTY-LICENSES.txt; do
		[ -s "$mounted/Cinearr.app/Contents/Resources/$f" ] || { echo "::error::no $f in the image"; exit 1; }
	done
	engine="$mounted/Cinearr.app/Contents/Helpers/Cinearr Player.app/Contents/MacOS/cinearr-player"
	if [ "$arch" = arm64 ] && [ "$(uname -m)" != arm64 ] || [ "$arch" = amd64 ] && ! arch -x86_64 /usr/bin/true 2>/dev/null; then
		echo "::notice::The $label player was not tried: this machine cannot run it."
	else
		"$engine" --no-config --version | head -n 1
		"$mounted/Cinearr.app/Contents/MacOS/cinearr" -version
		# a virtual machine (GitHub) has no real graphics card: the default
		# output of mpv, Vulkan over Metal, crashes there, that of the
		# unmodified mpv.app included. The engine and the configuration of
		# the image are then tried with its OpenGL output
		if [ "$(sysctl -n kern.hv_vmm_present 2>/dev/null)" = 1 ]; then
			try="$work/try-$arch/Cinearr Player.app/Contents"
			mkdir -p "$try/MacOS" "$try/Resources"
			ln -s "$(dirname "$engine")/../Resources/config" "$try/Resources/config"
			printf '#!/bin/sh\nexec "%s" --vo=libmpv "$@"\n' "$engine" > "$try/MacOS/cinearr-player"
			chmod +x "$try/MacOS/cinearr-player"
			engine="$try/MacOS/cinearr-player"
		fi
		CINEARR_TEST_PLAYER="$engine" go test -count=1 -v -run TestInstalledPlayer ./internal/player ./internal/app
	fi
	unmount
done
