Cinearr player
==============

The Cinearr player is made of two free programs:

mpv, the engine
  Windows   git afd386480c, x64 build of 2026-12-10 by shinchiro, unmodified
            (cinearr-player.exe is its mpv.exe, under another name)
            https://github.com/mpv-player/mpv/tree/afd386480c
            https://github.com/FFmpeg/FFmpeg/tree/a08586ab6
            build scripts, which fetch the sources of every library:
            https://github.com/shinchiro/mpv-winbuild-cmake/tree/75033c1e5b207aee88d0c44a5839331ba64dfb5d
  macOS     0.42.0, Apple silicon or Intel build published by the mpv project
            (cinearr-player is its mpv, under another name, in an application
            of its own signed with Cinearr)
            https://github.com/mpv-player/mpv/tree/v0.42.0
            https://github.com/FFmpeg/FFmpeg/tree/baa68e6
            the other libraries are those of Homebrew:
            https://github.com/Homebrew/homebrew-core
  Linux     not included: the player starts the mpv of your distribution
  Licence   GNU General Public License, version 3 or later, for these builds
            (mpv and FFmpeg with their GPL parts and the libraries they use):
            see LICENSE-mpv.txt

uosc, the interface (config/scripts/uosc and config/fonts)
  Version   5.13.0, unmodified, without its helper programs
            (scripts/uosc/bin), which download subtitles and updates outside
            Cinearr
  Licence   GNU Lesser General Public License, version 2.1: see
            LICENSE-uosc.txt
  Sources   https://github.com/tomasklaen/uosc/tree/5.13.0
  The icons are Material Icons by Google (Apache License 2.0).

config/mpv.conf, config/script-opts/uosc.conf and
config/scripts/cinearr-ui.lua are part of Cinearr (GNU GPL, version 3).

These programs come without any warranty. If you cannot get the sources at
the addresses above, ask for them in an issue of the Cinearr repository.
