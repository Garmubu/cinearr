Cinearr player
==============

The player installed with Cinearr is made of two free programs, unmodified:

mpv (cinearr-player.exe is its mpv.exe, under another name)
  Version   git afd386480c, Windows x64 build of 2026-12-10 by shinchiro
  Licence   GNU General Public License, version 3 or later, for this build
            (mpv and FFmpeg with their GPL parts and the libraries they use):
            see LICENSE-mpv.txt
  Sources   https://github.com/mpv-player/mpv/tree/afd386480c
            https://github.com/FFmpeg/FFmpeg/tree/a08586ab6
            build scripts, which fetch the sources of every library:
            https://github.com/shinchiro/mpv-winbuild-cmake/tree/75033c1e5b207aee88d0c44a5839331ba64dfb5d

uosc (config\scripts\uosc and config\fonts)
  Version   5.13.0, without its helper programs (scripts\uosc\bin), which
            download subtitles and updates outside Cinearr
  Licence   GNU Lesser General Public License, version 2.1: see
            LICENSE-uosc.txt
  Sources   https://github.com/tomasklaen/uosc/tree/5.13.0
  The icons are Material Icons by Google (Apache License 2.0).

config\mpv.conf, config\script-opts\uosc.conf and
config\scripts\cinearr-ui.lua are part of Cinearr (GNU GPL, version 3).

These programs come without any warranty. If you cannot get the sources at
the addresses above, ask for them in an issue of the Cinearr repository.
