# AGENTS.md — guide for AI coding assistants

This file describes Cinearr for AI assistants (Codex, Claude Code, Gemini CLI, Copilot, Cursor…). `CLAUDE.md`, `GEMINI.md` and `.github/copilot-instructions.md` point here. Human contributors: see [CONTRIBUTING.md](CONTRIBUTING.md).

## The project in one paragraph

Cinearr is a single desktop executable that does the job of Radarr (films), Sonarr (series), Prowlarr (indexers) and Bazarr (subtitles), drives the user's own torrent client (qBittorrent, Transmission, Deluge, µTorrent) or downloads by itself with its integrated client (`internal/bt`, beta), and opens their video player (VLC, MPC-HC, mpv). It is written in **Go with the standard library only**; the interface is a **vanilla JavaScript single-page app** embedded in the binary and shown in a Chromium-based browser in application mode. Much of the logic is **ported** from the *arr projects and Bazarr (see `CREDITS.md`).

## Commands

```bash
go build ./...                 # build everything
go run ./cmd/cinearr -debug    # run the app (opens a window; -browser / -no-window)
make test                      # go vet (linux, windows, darwin) + go test ./...
make lint                      # golangci-lint v2, configured in .golangci.yml (if installed)
make e2e                       # end-to-end: fake TMDB/tracker/torrent clients + Playwright
make release                   # every release file into dist/ (tools/release/package.sh)
gofmt -l .                     # must print nothing
```

Before declaring a change done: `gofmt -l .` is empty, `make test` passes and, for anything touching searches, downloads, import or the interface, `make e2e` passes (needs Python 3 and `pip install playwright && playwright install chromium`). Unit tests never use the network: they rely on `httptest` servers.

## Hard rules

1. **No new dependencies.** `go.mod` has no `require`; keep it so. No npm, no bundler, no framework for the interface.
2. **CGO_ENABLED=0** must keep working on Windows, macOS and Linux (amd64 and arm64). OS-specific code goes in files with build constraints (`*_windows.go`, `*_other.go`, `disk_unix.go`).
3. **Safety is a feature.** Never execute downloaded files. Keep the content checks before sending a release (`torrent.Inspect` in `app/release.go`), on magnet metadata (`app/monitor.go`) and at import (`app/importer.go`). Do not weaken the API guard (localhost only, `X-Cinearr: 1` header on non-GET requests), the content security policy in `internal/api/api.go` or, in server mode, the login (`internal/api/auth.go`, `internal/auth`): a new route is protected by default, and only the login page and what it loads are in `publicPaths`.
4. **Secrets.** Settings hold passwords, API keys and cookies. Never log them on purpose: the log writer cleans every line with `diag.RedactText` (Sonarr's rules: keys, passwords, tokens, cookies, passkeys, e-mails, user names in home paths), and URLs go through `diag.RedactURL`; add a rule in `internal/diag/redact.go` (with a test) for any new kind of secret. The application keys of OpenSubtitles.com and TMDB are injected at build time from the `OPENSUBTITLES_API_KEY` and `TMDB_API_KEY` environment variables (repository secrets for releases) and must never be committed. A key the user enters always comes first; when a service refuses a built-in key, the error says so and leads to the settings (`app.KeyProblems`).
5. **Every user-facing string is translated** (see Translations). English is the source language.
6. **Ported code stays faithful.** Regular expressions from Radarr, Sonarr and Prowlarr use .NET syntax and run on `internal/rx`: do not rewrite them for Go's `regexp`. Name the original class or file in a comment, and add new borrowings to `CREDITS.md`.
7. **The user's files are precious.** Nothing deletes library files unless the user ticked “also delete the files”, and even then they go through the recycle bin (`app/recycle.go`). The reset (`Store.Reset`) empties the settings and the library lists but never touches files; the folders are read again at the end of the wizard.
8. **Documentation.** The README is a short presentation for people discovering the project: keep it short, with no comparison to other software. Every user-visible change goes into the user guide `docs/guide.md`. Screenshots only show the demonstration data (`tools/e2e/screenshots.py`).

## Architecture

```
cmd/cinearr/            entry point: flags, data folder, single instance, window, shutdown
web/                    embedded interface (embed.go) — static/ = index.html, login.html (server mode), app.css, js/ (one script per view, login.js for the login page)
internal/
  api/                  HTTP JSON API under /api, used only by the interface
    api.go              server, guard, route table, status, activity
    settings.go         settings and their tests, players, folder picker
    discover.go         Discover (rows, search, lookup), TMDB details
    movies.go           film routes
    series.go           series routes
    library.go          library scan, reset
    media.go            playback and subtitle routes, shared by films and episodes
    lists.go            import lists: kinds, state, test, read now, CSV file
    recycle.go          Recycle bin tab: content of the bins, deletion by the ids of the listing (never by path)
    crossseed.go        cross-seeds of a film or a series, search from its page, removal
    search.go           manual searches streamed as the indexers answer (NDJSON, …/search/stream)
    indexers.go         indexers, proxy test, paused sources
    auth.go             server mode: login page and account routes, authorize (session cookie or X-Api-Key), health check, download of a video with byte ranges
    diagnostic.go       log, crash report, diagnostic zip (secrets redacted)
  app/                  orchestration (the "service" layer)
    app.go              App struct, cached clients, busy flags, history, background loop
    ref.go              Ref (a film, a series or an episode): blocklist, history, and the cancel, failure and loss of a download, shared by films and series
    movies.go           films: add, refresh, search, automatic search, grab, cancel, delete
    series.go           series: add (seasons from TMDB), refresh, delete
    series_search.go    series: searches, season packs, grab, cancel
    release.go          fetch .torrent / magnet, safety check, send to the torrent client
    monitor.go          polling of the torrent client (one loop for films and series), cleanup after seeding
    importer.go         checks and import into the library (hard link, copy or move), shared by import_movie.go and import_series.go
    scan.go             reading of the library folders (at launch and on demand), rebuild of a damaged library; scan_movies.go and scan_series.go read each folder
    subfiles.go         subtitles of a video: tracks inside it, files of the release (copied at import), language of a file found by hand
    folders.go          checks of the films and series folders (system folders, nesting, download folder), folder change
    recycle.go          recycle bin of the library folders; recycle_bin.go lists the bins and empties them (day folders only, links never followed)
    media.go            what the subtitles (subtitles.go) and the playback (playback.go) read of a film or an episode
    lists.go            import lists: reading every ListIntervalHours, additions, titles already handled, CSV file import
    downloads.go        rows of the Downloads page (one per torrent, whatever the client), files and trackers of a torrent (never the address of a tracker: it holds the passkey)
    shares.go           integrated client: space its imported torrents take (hard link or copy), deletion of their files without ever a file of the library (keeper)
    crossseed.go        cross-seed (off by default): queue of the sources after the import, search on the trackers ticked, candidates, hard links, followed with their source; nothing runs while it is off
    crossseed_activity.go reports of the searches (Activity), searches made again after an error, catch-up, titles concerned
  decision/             decision engine: decision.go (films, Radarr), episodes.go (series, Sonarr)
  parser/               release name parser: parser.go, quality.go, language.go, releasegroup.go (Radarr), episode.go (series)
  quality/              quality catalogue and definitions, file extension risks
  indexer/              manager (parallel searches, progress as each indexer answers, private trackers), repository (Prowlarr definitions), torznab.go
  indexer/cardigann/    Cardigann engine (port of Prowlarr): definitions, templates, filters, login, search (request.go: CardigannRequestGenerator, parse.go: CardigannParser)
  indexer/native/       built-in indexers ported from the C# of Prowlarr, for sites with no YAML definition: native.go (registry, requests, rate limits, categories), one file per site or family (xthor.go, avistaz.go, hdbits.go, ptp.go, btn.go, beyondhd.go, filelist.go, iptorrents.go, torrentday.go), UPSTREAM.json, testdata (recorded answers)
  auth/                 server mode: the account (PBKDF2-SHA256), sessions (hashed tokens), API key, failed logins, auth.json
  dlclient/             torrent clients behind one interface: qbittorrent, transmission, deluge, utorrent, builtin (the integrated client); crossseed.go: Seeder (add paused over existing data, check, start or remove without data), never used by Add; testdata/requests: the requests of every client, compared with references (non-regression)
  crossseed/            cross-seed: strict comparison of two torrents (match.go), crossseeds.json (state.go) and crossseed-reports.json (reports.go), created only when it runs, pace of the requests (limit.go)
  bt/                   integrated BitTorrent client (beta): meta.go (metainfo, safe paths), storage.go (files, single writer), wire.go and peer.go (peer protocol), tracker.go (HTTP and UDP), runner.go (loop of a torrent), with download.go (pieces), metadata.go (magnet links) and swarm.go (connections, choking), session.go (queue of one download at a time, persistence, incoming connections)
  tmdb/                 TMDB client: tmdb.go (films), tv.go (series, seasons), titles.go (alternative titles and translations of both), entries.go (lists, collections, credits, find by id)
  lists/                import lists (Radarr's and Sonarr's): Letterboxd, Trakt, TMDB, RSS, JSON, Radarr/Sonarr, CSV files; resolve.go finds the TMDB id of a title
  subtitles/            Bazarr scores (subtitles.go), provider catalog (catalog.go), providers; lang.go: language codes, language of a file name or of a subtitle text
  mediainfo/            subtitle tracks inside a video (Matroska and MP4 headers), no external tool
  player/               detection, launch and automatic installation of VLC / MPC-HC / mpv; cinearr.go: the Cinearr player of the Windows installer (command line, translated texts, start checked); testdata/commands.txt: the command lines of the other players, compared with references (non-regression)
  player/mpvipc/        JSON interface of mpv (named pipe on Windows, opened for overlapped operations; Unix socket elsewhere)
  store/                persistence as JSON files in the data folder: store.go (files, recovery), settings.go (defaults, migrations), library.go (films, series), records.go (lists, blocklist, history), backup.go
  model/                shared types: Release, Movie, Series, Season, Episode, Download…
  i18n/                 translations: i18n.go + locales/{fr,es,it,de,pt,pt-br}.json
  rx/                   .NET-compatible regular expression engine
  dom/, yaml/           HTML/CSS-selector and YAML parsers for Cardigann definitions
  torrent/              bencode, info-hash, magnets, safety inspection of file lists
  diag/                 log, detailed mode, crash capture, secret redaction (redact.go)
  proxy/                HTTP/SOCKS5 proxy for the indexers (and optionally TMDB, subtitles, the integrated client: Dial in dial.go); local addresses direct
  backoff/              pause of the indexers and subtitle providers that keep failing (Radarr's escalation)
  update/               latest release of a channel (stable or beta) on GitHub, version comparison (X.Y.Z and betas X.Y.Z_N), checked downloads (updater, settings, the update notice `GET /api/update/notice` and the change of channel in api/update.go, `js/update.js`); data backups before a beta or an older version: store/backup.go
  desktop/              application window, native dialogs, folder picker
tools/e2e/              end-to-end harness (fakes) and Python drivers
tools/veille-prowlarr/  weekly report of the indexers hard-coded in Prowlarr that changed (workflow veille-prowlarr.yml, issue labelled veille-prowlarr)
Dockerfile              image of the server mode (distroless, nonroot, CINEARR_SERVER=1, /config); built in CI, pushed to ghcr.io by release.yml
deploy/docker/          compose.yaml (Cinearr, optional qBittorrent, gluetun example) and .env.example
cmd/cinearr-update/     update.exe (Windows): downloads the new installer and runs it in update mode
cmd/cinearr-uninstall/  uninstall.exe (Windows): asks whether the data is deleted, runs the Inno Setup uninstaller
packaging/player/       Cinearr player: versions.env (mpv and uosc, fixed versions and SHA-256), fetch.sh (its folder for the installer), config/ (mpv.conf, uosc.conf, scripts/cinearr-ui.lua: the audio and subtitle menus), README.txt and licences
packaging/              icons, Windows resources (go-winres) and installer (Inno Setup), Cinearr.app Info.plist, Linux scripts
tools/release/          package.sh: every file of a release; test-setup.ps1: tries the Windows installer and the installed player before the release is published
```

### Data flow

`Discover (TMDB) → library (store) → search (indexer manager → Cardigann/Torznab/built-in) → decision (parser + profile) → release.send (safety check, torrent client) → monitor (poll every 5 s) → importer (checks, library) → media (subtitles, player)`.

### State and persistence

- `store.Store` keeps everything in memory and writes JSON files atomically (`settings.json`, `library.json`, `series.json`, `history.json`, `blocklist.json`, `lists.json` for the state of the import lists).
- Getters return **copies**. Change data only through `Store.UpdateMovie(id, fn)` / `Store.UpdateSeries(id, fn)`, which run `fn` under the lock and save only when something changed. Never keep a pointer into the store.
- Old settings are migrated in `Settings.migrate()` (called on load and save); add migrations there when a field changes.
- Film status: `wanted → downloading → importing → available` (or `failed`). Episode status: `""` (nothing asked) then the same values; a series download (`model.SeriesDownload`) lists the episodes it covers.

### Interface (`web/static/js/`)

- No build step: one classic script per view (`discover.js`, `library.js`, `movie.js`, `series.js`, `settings.js` and one `settings-*.js` per large tab…), loaded in order by `index.html` after `core.js` (helpers, translation, dialogs, navigation, the `actions` table) and `forms.js` (form fields), and before `main.js` (start). They share the global scope: declare a name in one file only, and run nothing at load time that needs a later file.
- Views are functions `viewX(v, arg)` selected by the hash route (`#/discover`, `#/library/series`, `#/movie/27205`, `#/series/1920`, `#/settings/subtitles`…).
- **Strict CSP**: no inline handlers or scripts. Clicks are delegated: elements carry `data-act="name"` and each view adds its handlers to the `actions` object with `Object.assign(actions, {…})`. Checkboxes keep their native behaviour.
- Escape every dynamic value with `esc()`; translate with `t('English text', {params})` (or `te()` when the result goes into HTML and contains user data).
- `refreshStatus()` polls `/api/status`, `/api/movies` and `/api/series` every 3 s and calls `state.refresh` to redraw the current view.
- Server mode: `serverMode()` and `canPlay()` (from `/api/status`) replace what needs the computer of the user (playback, players, native dialogs) with what works in a remote browser (`fileLink()` to download a video); `body.server-mode` hides the buttons `data-act="pick"`, `"pick-file"` and `"open-logs"`. The login page (`login.html`, `js/login.js`) is standalone and shares no code with the interface.

### Translations

- English strings are written directly in the code: Go uses `i18n.T`, `i18n.Tf` (printf-style), `i18n.New`, `i18n.Errorf`; history messages are format strings translated by `a.history`, `a.seriesHistory` and `a.recordFor`; the interface uses `t()`, `te()`, `plural()`.
- Each new string must be added to the six catalogs `internal/i18n/locales/{fr,es,it,de,pt,pt-br}.json` (key = the English text; `pt` is the Portuguese of Portugal, `pt-br` that of Brazil). Missing keys fall back to English. `go test ./internal/i18n` checks that every translation keeps the placeholders (`%s`, `%d`, `{name}`).
- Write the interface text as the usual software of this kind does: short and formal, sentence case, no conversational tone and no explanation of why a choice is good. Buttons are verbs (“Delete the film”), help texts state what a setting does in one or two sentences. Formal address everywhere: *vous*, *usted*, *Sie*, *você* (Brazil) or impersonal forms (Portugal); Italian uses *tu*, as Italian software does. Portuguese keeps the vocabulary of each country (*ficheiro, transferir, definições* in Portugal; *arquivo, baixar, configurações* in Brazil) and their quotation marks (« » and “ ”). German capitalises the first word after a colon when a full sentence follows.
- Product names, quality names (Bluray-1080p) and release titles are not translated.

## Recipes

- **Add a torrent client**: implement `dlclient.Client` in `internal/dlclient/<name>.go`, add it to `Clients` and to `New` in `dlclient.go`, with tests on an `httptest` server. The interface lists clients from `/api/download-clients`.
- **Add a subtitle provider**: implement `subtitles.Provider` (and `Tester`; `SupportsEpisodes()` if it has series), register it in `Catalog()` in `catalog.go` with its fields and its `Films` / `Series` flags, add a test with a fake server, credit the source in `CREDITS.md`. Users can also add sites themselves without code: `custom-api` (any OpenSubtitles-compatible API, reusing the `OpenSubtitles` client with another address) and `custom-link` (a search page opened in the browser, then *Add a subtitle file*).
- **Add a player**: detection and arguments in `internal/player/player.go` (family, arguments for title, subtitles, languages, resume), optional installer in `install.go`.
- **Add an interface language**: add it to `i18n.Languages`, create `locales/<code>.json` from `fr.json`, add it to `UI_LANGUAGES` and `LOCALES` in `js/core.js`, to `desktop.SystemLanguage` (updater and uninstaller on Windows) and to the `[Languages]` and `[CustomMessages]` of `packaging/windows/cinearr.iss`.
- **Add a kind of import list**: a fetch function in `internal/lists` returning `[]Item` with whatever ids the source knows (`Resolve` finds the TMDB id), registered in `Catalog()` with its fields (a secret field is named `apiKey` so the diagnostic hides it), a test on an `httptest` server, the source credited in `CREDITS.md`.
- **Add a setting**: field in `store.Settings` (with a default in `Defaults()` and a migration if needed), form field in the function of the right tab (`generalTab`, `clientTab`… in `js/settings.js` and `js/settings-*.js`) using `field()` / `check()` / `select()` with a `data-bind` path, translations.
- **Add a built-in indexer** (a site Prowlarr handles in C#, with no YAML definition): a file in `internal/indexer/native` registering a `Definition` (fields in the Cardigann format, ids it searches by, Prowlarr's rate limit, search and parsing ported from the C#, the source files and commit in its header comment), tests on recorded answers (Prowlarr's test files when it has some), its entry in `UPSTREAM.json`, `CREDITS.md`, the guide and the translations of its field labels. The manager, the API and the interface need no change.
- **Follow Prowlarr's hard-coded indexers**: `internal/indexer/native/UPSTREAM.json` lists, for each indexer ported from the C# of Prowlarr, its source paths and the commit it was ported from (`ported_from`). The weekly workflow `veille-prowlarr.yml` (`tools/veille-prowlarr`) reports the changes of Prowlarr after that commit as fixes to carry over: when you port an indexer or carry over a fix, update its entry in the same change.
- **Change the decision rules**: `internal/decision`; keep the rejection messages translated and add a case to the tests.

- **Change the Cinearr player**: uosc stays unmodified; use `config/script-opts/uosc.conf`, its messages from `scripts/cinearr-ui.lua`, and the controls and texts given by `internal/player/cinearr.go` (translated). To move to another version of mpv or uosc, change `versions.env` (shinchiro keeps the last 30 builds only: `fetch.sh` stops once the one chosen is gone), `README.txt` (versions and sources) and check that `test-setup.ps1` passes. `CINEARR_TEST_PLAYER=<engine> go test -run TestInstalledPlayer ./internal/player` works the menus of a real player.

## Releases

- **A release, stable or beta, is published only when the user explicitly asks for it.** Merging to `main` publishes nothing.
- Two channels. **Stable**: push the branch `release/X.Y.Z` (for instance `release/0.9.0`). **Beta**: push `beta/X.Y.Z_N` (for instance `beta/0.9.0_1`), where `X.Y.Z` is the coming stable version and `N` a build number from 1. Both run `.github/workflows/release.yml`, which checks the name, refuses a tag that exists and a beta of a version already out as stable, and deletes the branch after success; `release-macos.yml` adds the macOS disk images afterwards.
- Order of the versions (`internal/update`): `0.9.0_1` < `0.9.0_2` < `0.9.0_10` < `0.9.0` < `0.9.1_1`. A stable installation is never offered a beta; a beta installation is offered only newer betas.
- A beta is a GitHub pre-release, never the latest release (`GET /releases/latest`, used by every installed version, ignores it); its Docker image is tagged `X.Y.Z_N` and `beta`, never `latest` or `X.Y`; its notes are the `## [Unreleased]` section of `CHANGELOG.md`, which it does not change. A stable release takes its notes from `## [X.Y.Z]`: rename `[Unreleased]` before pushing `release/X.Y.Z`.
- **Data of a beta**: a beta must never make the data unreadable by the previous stable version. Add new data as optional fields (ignored by older versions) or in a file of its own, never as a required field of an existing file. When a change of format cannot be avoided, the stable version must read both formats, or the notes of the beta must say so clearly. Cinearr backs the data files up (`Store.Backup`) before a first beta and before any return to an older version.

## Testing notes

- `internal/parser/testdata/radarr_cases.json` holds 683 cases extracted from Radarr's NUnit fixtures: they must all pass.
- `tools/e2e/main.go` starts the real application on `127.0.0.1:7980` with fake TMDB (films Inception…, series Twin Peaks), a fake Cardigann tracker (including a malicious release) and fake qBittorrent and Transmission that “download” sparse files; `swarm.go` seeds a real release with a second session of the integrated client, which the interface test downloads, imports and seeds for real. `internal/bt` tests transfers between sessions on the loopback (download, magnet, queue, restart, SOCKS5 proxy, unsafe paths). `tools/e2e/fakebin/vlc` is a fake player that records its arguments.
- `packaging/linux/uninstall_test.go` runs `uninstall.sh` in a temporary home and checks that only the program and the data folder of Cinearr go.
- `tools/e2e/series_api.py` tests the series flow through the API; `tools/e2e/drive_ui.py` drives the whole interface (in French) and fails on any console error; `tools/e2e/screenshots.py` regenerates `docs/screenshots/` from the demonstration data (`E2E_DEMO=1`: open films, public-domain classics, a Creative Commons series; generated posters).

## Style

- `gofmt`, comments and identifiers in English, short doc comments on exported identifiers and on non-obvious functions.
- Errors: lowercase messages (product names excepted), wrapped with `%w` when they carry a cause.
- JSON fields in camelCase. API handlers read their JSON body with `readJSON` and return `(any, error)`; the error message is shown to the user, so it must be translated and understandable.
- Prefer small shared helpers over copies: films and series share the downloads, monitoring, import, subtitle and playback code in `internal/app` through `Ref` (`ref.go`), and the playback and subtitle routes in `internal/api/media.go`.
- Keep the binary small and the interface fast: no heavy assets, lazy loading of posters, no polling faster than the existing loops.
