# Contributing to Cinearr

Thanks for your interest! Bug reports, translations, new torrent clients, subtitle providers or players, and fixes are all welcome.

If you work with an AI coding assistant, it will find the project guide in [AGENTS.md](AGENTS.md) (also loaded through `CLAUDE.md`, `GEMINI.md` and `.github/copilot-instructions.md`). That file is the reference for the architecture and the rules below; this one is the short version for humans.

## Reporting a problem

1. Reproduce it with **Detailed log** enabled (*Settings › Data and diagnostics*).
2. Click **Export a diagnostic**: the zip contains the log, the version, the system, the settings, the library and the history, with passwords, keys, cookies and passkeys hidden.
3. Open an issue describing what you did, what you expected and what happened, and attach the zip.

A security problem is not reported in an issue, but in private: see [SECURITY.md](SECURITY.md).

Never post your settings file or a log exported by other means: they may contain credentials.

## Development setup

You only need **Go 1.26 or newer** (an older one, from 1.21, downloads it by itself). The few modules used are downloaded by the first build.

```bash
git clone https://github.com/<you>/cinearr && cd cinearr
go run ./cmd/cinearr -debug -data ./data    # a separate data folder for development
```

Useful options: `-browser` (open in your browser), `-no-window`, `-listen 127.0.0.1:7979`.

| Command | What it does |
|---|---|
| `make test` | `go vet` for Linux, Windows and macOS, then `go test ./...` |
| `make lint` | golangci-lint with the configuration in `.golangci.yml` (the version is the one of `.github/workflows/ci.yml`) |
| `go test -race ./...` | The same tests, looking for data used by two parts of the application at the same time (needs a C compiler) |
| `make e2e` | End-to-end tests (see below) |
| `make release` | Builds every release file into `dist/` (`tools/release/package.sh`) |
| `gofmt -l .` | Must print nothing |

GitHub makes these checks on each pull request, which is merged once they pass: `test`, `e2e`, `lint` (`gofmt` and golangci-lint), `race`, `player-linux`, `docker` and `keys`.

### End-to-end tests

`tools/e2e` starts the real application on `http://127.0.0.1:7980` against local fakes: TMDB (films and the series *Twin Peaks*), a Cardigann tracker that also serves a malicious release, qBittorrent and Transmission that “download” sparse files, and a fake VLC that records its arguments. Nothing goes to the network.

```bash
pip install -r tools/e2e/requirements.txt && playwright install chromium
make e2e
```

It runs `series_api.py` (series flow through the API), `drive_ui.py` (setup wizard, films, series, settings, reset, in French), `discover_ui.py` (Discover with a slow TMDB) and `server_ui.py` (server mode and its login), and fails on any error, including JavaScript console errors. Screenshots land in `e2e-shots/`.

You can also start the harness alone and use the interface by hand:

```bash
PATH="$PWD/tools/e2e/fakebin:$PATH" go run ./tools/e2e
```

The screenshots of the README (`docs/screenshots/`) are made by the maintainer: leave them as they are in a pull request, and say which ones your change makes obsolete. The presentation page shows a part of those named in `shots` (`tools/site/main.go`). With `E2E_DEMO=1`, the harness above has demonstration data instead (open films of the Blender Foundation, public-domain classics, a Creative Commons series).

The detailed documentation for users is [docs/guide.md](docs/guide.md); keep the README short and update the guide and the `## [Unreleased]` section of [CHANGELOG.md](CHANGELOG.md) with every user-visible change.

The page that presents Cinearr is in `site/`: `go run ./tools/site` builds it into `dist/site`, and the *Pages* workflow publishes it when it changes on `main` and after each release.

## Ground rules

- **Few dependencies, chosen**: a module replaces code that is hard to maintain or makes a requested feature possible. Ask before adding one, in an issue. It must be pure Go, maintained, under a licence compatible with the GPL-3.0, and bring few other modules; name it in `CREDITS.md`.
- `CGO_ENABLED=0`, and the six targets must keep building. Put OS-specific code in files with build constraints.
- **Interface**: plain JavaScript, HTML and CSS in `web/static/`, no framework or build step. The content security policy forbids inline handlers: use `data-act` attributes and the `actions` object (`web/static/js/`, one script per view).
- **Safety**: never execute a downloaded file; keep the content checks; never log secrets.
- **Faithful ports**: logic taken from Radarr, Sonarr, Prowlarr or Bazarr keeps its behaviour and its regular expressions (they run on `internal/rx`, which uses a port of the .NET engine). Mention the source in a comment and in [CREDITS.md](CREDITS.md).
- **Tests without network**: use `httptest` servers for every remote service.
- **Small, focused pull requests**, with tests for new behaviour and a description of what you checked.

## Translations

The interface and the messages are written in English in the code and translated through one catalog per language in `internal/i18n/locales/` (`fr.json`, `es.json`, `it.json`, `de.json`, `pt.json` for Portugal, `pt-br.json` for Brazil). The key is the English text, the value its translation:

```json
"{n} episodes selected": "{n} épisodes sélectionnés"
```

- Keep the placeholders exactly (`{name}`, `%s`, `%d`, `%%`): `go test ./internal/i18n` checks them.
- A missing key falls back to English, so partial catalogs are fine.
- To add a language: copy `fr.json`, translate the values, then add the language to `i18n.Languages` (`internal/i18n/i18n.go`), to `UI_LANGUAGES` and `LOCALES` in `web/static/js/core.js` and, for the Windows programs, to `desktop.SystemLanguage` (`internal/desktop`) and `packaging/windows/cinearr.iss`.

## Where things live

| You want to… | Look at |
|---|---|
| Change how releases are accepted or ranked | `internal/decision` (films: `decision.go`, series: `episodes.go`) |
| Recognise a new release naming scheme | `internal/parser` (`parser.go`, `episode.go`) with test cases |
| Support a new torrent client | `internal/dlclient` (implement `Client`, register it in `Clients` and `New`) |
| Add a subtitle provider | `internal/subtitles` (`catalog.go` + a provider) |
| Support another player | `internal/player` |
| Change searches, downloads or imports | `internal/app` (`movies.go`, `series_search.go`, `ref.go`, `release.go`, `monitor.go`, `importer.go`, `import_movie.go`, `import_series.go`) |
| Change the interface | `web/static/js/` (one script per view), `web/static/app.css` |
| Add an API route | `internal/api` (one file per part of the interface: `movies.go`, `series.go`, `media.go`, `settings.go`…) |

## Releases

To publish a version, push a branch named `release/MAJOR.MINOR.PATCH`, or `beta/MAJOR.MINOR.PATCH_BUILD` for a beta of a coming version:

```bash
git push origin main:release/0.2.0
git push origin main:beta/0.3.0_1
```

The release workflow (`.github/workflows/release.yml`):

1. checks the name (a version already published is refused, and so is a beta of a version already out) and runs the tests on Windows and Linux;
2. builds every file with `tools/release/package.sh` (portable Windows archives, Linux archives with `install.sh`, `update.sh` and `uninstall.sh`, `Cinearr.app`, and the files of the Windows installer), with the icons and version information made by `go-winres` from `packaging/windows/winres-*.json`;
3. builds `Cinearr-Setup-X.Y.Z.exe` with Inno Setup (`packaging/windows/cinearr.iss`) on Windows, with the Cinearr player (`packaging/player/fetch.sh`: mpv and uosc, fixed versions), and tries it (`tools/release/test-setup.ps1`);
4. builds and pushes the Docker image `ghcr.io/garmubu/cinearr` (linux/amd64 and linux/arm64), tagged `0.2.0`, `0.2` and `latest`, or for a beta `0.3.0_1` and `beta` only;
5. creates the tag `v0.2.0` and publishes the GitHub release with the Windows and Linux files and `checksums.txt`; its notes say that the macOS version is not available yet. A beta is a pre-release, never the latest release;
6. deletes the `release/0.2.0` branch: only the tag and the release remain. If any step fails, the branch is kept, so a fix can be pushed to it or the workflow run again;
7. starts the *Release macOS* workflow (`.github/workflows/release-macos.yml`): it runs the tests on macOS, builds the `.dmg` disk images from the tag (`tools/release/macos-dmg.sh`: Cinearr player, ad hoc signature, and a try of the player of each image), adds them to the release with a new `checksums.txt`, and removes the line about macOS from the notes.

macOS is kept apart because GitHub sometimes has no macOS machine for a long time: the Windows and Linux files are published without waiting for one. GitHub cancels a job that waits about 15 minutes for a macOS machine; *Release macOS* then starts itself again (one run per attempt, named with its number) for up to 24 hours after the first attempt (`RETRY_HOURS`), so the disk images come as soon as a machine is free, with nobody watching. A real failure (tests, signature, upload) is not retried. To stop the attempts, cancel the run in progress. After 24 hours, or after a failure, start it again by hand: *Actions › Release macOS › Run workflow*, with the version (`0.2.0`). In the CI of the pull requests, the macOS tests are the `test-macos` job, which nothing waits for and which is not a required check of `main`: a pull request can be merged without it, but when its tests fail it is red.

The Windows updater (`update.exe`, `cmd/cinearr-update`) and the in-app update check look for the installer and `checksums.txt` in the latest release of their channel: keep the file names of `package.sh` and of the installer. The entry `## [0.2.0]` of `CHANGELOG.md` becomes the text of the release (for a beta, `## [Unreleased]`, which stays as it is). The repository secrets `OPENSUBTITLES_API_KEY` and `TMDB_API_KEY`, when set, are built into the executables so that users need no key of their own; they must never appear in the repository. The *Built-in keys* step of the workflows (and the `keys` job of the CI) says which ones are set, without showing them. To build with keys locally: `OPENSUBTITLES_API_KEY=… TMDB_API_KEY=… make build`; for the Docker image, they are BuildKit secrets (see the `Dockerfile`), never build arguments.

## License

By contributing, you agree that your contributions are licensed under the GNU General Public License v3.0, like the rest of the project.
