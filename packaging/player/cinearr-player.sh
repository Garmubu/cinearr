#!/bin/sh
# The engine of the Cinearr player on Linux: the mpv of the distribution.
# Cinearr starts it with the configuration beside this file; a personal
# configuration of mpv is neither read nor changed.
exec mpv "$@"
