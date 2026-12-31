#!/bin/sh
# Runs the end-to-end tests against the local fakes (no network needed):
#   1. series_api.py  - the series flow through the API
#   2. drive_ui.py    - the whole interface with Playwright (setup wizard,
#                       films, series, settings, reset)
#   3. discover_ui.py - Discover with a slow TMDB, restarts included
#   4. genre_ui.py    - the pages of the genres, with thousands of titles
#   5. people_ui.py   - the pages of the trades, 500 people in each
#   6. server_ui.py   - the server mode (CINEARR_SERVER=1): login, forced
#                       change of the password, account, sign-out
# Needs Python 3 and Playwright:
#   pip install -r tools/e2e/requirements.txt && playwright install chromium
set -e
cd "$(dirname "$0")/../.."
# built like an official release: with a built-in TMDB key (the fake TMDB
# accepts it), so the wizard has no TMDB step
go build -ldflags "-X cinearr/internal/tmdb.BuiltinKey=e2e-built-in" -o bin/e2e ./tools/e2e
export PATH="$PWD/tools/e2e/fakebin:$PATH"
export CINEARR_PLAYER_LOG=/tmp/cinearr-player-args.txt
# the requests to real sites meet a proxy that is not there; those to the local
# fakes do without it
export HTTP_PROXY=http://127.0.0.1:9 HTTPS_PROXY=http://127.0.0.1:9 NO_PROXY=127.0.0.1,localhost
export http_proxy=$HTTP_PROXY https_proxy=$HTTPS_PROXY no_proxy=$NO_PROXY

start() {
	: > /tmp/e2e.log # that of the run before is not read
	bin/e2e > /tmp/e2e.log 2>&1 &
	pid=$!
	i=0
	until grep -q '^E2E ' /tmp/e2e.log 2>/dev/null; do
		i=$((i + 1))
		[ $i -gt 100 ] && { cat /tmp/e2e.log; kill $pid; exit 1; }
		sleep 0.1
	done
}
stop() { kill $pid 2>/dev/null || true; wait $pid 2>/dev/null || true; }
trap stop EXIT

start
python3 tools/e2e/series_api.py
stop
start
python3 tools/e2e/drive_ui.py
stop
python3 tools/e2e/discover_ui.py
python3 tools/e2e/genre_ui.py
python3 tools/e2e/people_ui.py
go build -o bin/cinearr-e2e ./cmd/cinearr
python3 tools/e2e/server_ui.py
