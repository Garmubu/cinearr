# Credits

Cinearr is a derivative work, distributed under GPL-3.0, of free software projects whose logic, regular expressions and data it reuses. Thanks to their authors and contributors.

| Project | License | Reused in Cinearr |
|---|---|---|
| [Radarr](https://github.com/Radarr/Radarr) | GPL-3.0 | `internal/parser` (Parser, QualityParser, LanguageParser, ReleaseGroupParser), `internal/quality` (Quality, QualityDefinition, QualityFinder, MediaFileExtensions, FileExtensions), `internal/decision` (specifications and DownloadDecisionComparer), `internal/dlclient` (QBittorrentProxyV2, TransmissionProxy and TransmissionBase, DelugeProxy and Deluge, UTorrentProxy and UTorrent), `internal/app/importer.go` (DownloadedMovieImportService: import and safety checks), `internal/app/monitor.go` (download client polling, failed download handling), `internal/lists` (import lists: RSSImportParser and PlexRssImportParser, RadarrListParser, StevenLu, TraktListRequestGenerator and TraktPopularRequestGenerator, TMDb lists, list exclusions), parser test cases in `internal/parser/testdata` |
| [Sonarr](https://github.com/Sonarr/Sonarr) | GPL-3.0 | Series support: naming schemes of `internal/parser/episode.go` (ParsedEpisodeInfo), episode decisions and season pack / episode count ranking in `internal/decision/episodes.go` (DownloadDecisionComparer), season then episode searches in `internal/app/series_search.go` (ReleaseSearchService), import layout, `internal/lists` (Custom and Sonarr import lists) |
| [Prowlarr](https://github.com/Prowlarr/Prowlarr) | GPL-3.0 | `internal/indexer/cardigann` (CardigannBase, CardigannParser, CardigannRequestGenerator, CardigannDefinition), Newznab categories, MagnetLinkBuilder, ParseUtil, DateTimeUtil, template tests; built-in indexers ported in `internal/indexer/native` (Anidex; Anidub; Xthor: Xthor, XthorRequestGenerator, XthorParser, XthorResponse, XthorSettings, XthorProperties; AvistaZ family: AvistazBase, AvistazRequestGenerator, AvistazParserBase, AvistazApi, AvistazSettings, AvistaZ, PrivateHD, CinemaZ, ExoticaZ, AnimeZ; BeyondHD; BroadcasTheNet: BroadcastheNet, BroadcastheNetRequestGenerator, BroadcastheNetParser and its API classes, JsonRpcRequestBuilder; FileList: FileList, FileListRequestGenerator, FileListParser, FileListApi, FileListSettings; HDBits: HDBits, HDBitsRequestGenerator, HDBitsParser, HDBitsApi, HDBitsSettings; IPTorrents; Knaben; PassThePopcorn: PassThePopcorn, PassThePopcornRequestGenerator, PassThePopcornParser, PassThePopcornApi, PassThePopcornSettings; RuTracker: RuTracker, RuTrackerRequestGenerator, RuTrackerParser, RuTrackerTitleParser; SubsPlease; Toloka: Toloka, TolokaRequestGenerator, TolokaParser, TolokaTitleParser; TorrentDay; TorrentsCSV; UniOtaku: Uniotaku; SearchCriteriaBase and TvSearchCriteria search terms, IndexerBase.FilterReleasesByQuery), test files of the Avistaz, PrivateHD, Exoticaz, HdBits, PTP and FileList indexers in `internal/indexer/native/testdata` |
| [Prowlarr Indexers](https://github.com/Prowlarr/Indexers) | see the repository | YAML site definitions, downloaded at runtime from `indexers.prowlarr.com` (not included in the repository) |
| [Cardigann](https://github.com/cardigann/cardigann) | see the repository | Original format of the indexer definitions |
| [Bazarr](https://github.com/morpheus65535/bazarr) | GPL-3.0 | `internal/subtitles`: film and episode subtitle scores (subliminal_patch/score.py), logic of the OpenSubtitles.com, SubDL, Subsource, YIFY Subtitles, Subsynchro, Gestdown (Addic7ed), TVsubtitles and BetaSeries providers |
| [subliminal](https://github.com/Diaoul/subliminal) | MIT | Equivalent release groups, OpenSubtitles hash, TVsubtitles download pages |
| [Gestdown](https://www.gestdown.info) | — | Public API of the Addic7ed subtitles, used by the Gestdown provider (no code reused) |
| [Jellyfin](https://github.com/jellyfin/jellyfin) | GPL-2.0 | Inspiration only, no code reused: playback is handed to a native player started as an external program |
| [cross-seed](https://github.com/cross-seed/cross-seed) | Apache-2.0 | Inspiration only, no code reused: `internal/crossseed`, the idea of the cross-seed (the same files found on other trackers, added paused over the data already there, checked, then seeded) |
| [OpenWebView2Loader](https://github.com/jchv/OpenWebView2Loader), [go-webview2](https://github.com/wailsapp/go-webview2) | ISC, MIT | `internal/webview2`: how WebView2 is found and started without its loader, and how its methods are called from Go. WebView2 itself belongs to Microsoft: it is part of Windows, or downloaded from Microsoft, and is not in the files of Cinearr |

The Cinearr player (`packaging/player`) is made of two unmodified programs: [mpv](https://mpv.io) (GPL-3.0 or later, with FFmpeg), in the Windows build of [shinchiro](https://github.com/shinchiro/mpv-winbuild-cmake) and in the macOS builds of the mpv project (on Linux, the one of the distribution is used, not included), and [uosc](https://github.com/tomasklaen/uosc) (LGPL-2.1) without its helper programs. Their versions, licences and sources are in `packaging/player/README.txt`, installed with them. The other files of its configuration were written for Cinearr.

Other supported players (not included in the executable; VLC and MPC-HC can be downloaded by Cinearr from their official sites, at the user's request): [VLC](https://www.videolan.org/vlc/) (GPL-2.0, VideoLAN), [MPC-HC](https://github.com/clsid2/mpc-hc) (GPL-3.0), [mpv](https://mpv.io) (GPL-2.0+ / LGPL).

## Modules compiled into Cinearr

Their complete licences are in `THIRD-PARTY-LICENSES.txt`, joined to every published file (`tools/licenses`).

| Module | License | Used for |
|---|---|---|
| `Go` | BSD-3-Clause | The language and its standard library |
| `github.com/dlclark/regexp2/v2` | MIT | The regular expressions of the projects above and of the indexer definitions: a port of the .NET engine they were written for (`internal/rx`) |
| `golang.org/x/net` | BSD-3-Clause | The reading of the pages of the sites, corrected as in a browser (`internal/dom`) |
| `github.com/andybalholm/cascadia` | BSD-2-Clause | The CSS selectors of the indexer definitions (`internal/dom`) |
| `go.yaml.in/yaml/v4` | Apache-2.0 and MIT | The reading of the indexer definitions (`internal/indexer/cardigann`) |
| `github.com/nwaples/rardecode/v2` | BSD-2-Clause | The releases in RAR archives (`internal/app/archive.go`) |
| `github.com/fsnotify/fsnotify` | BSD-3-Clause | The changes in the films and series folders on macOS and Linux (`internal/watch`) |
| `github.com/huin/goupnp` | BSD-2-Clause | The search of the DLNA televisions and their remote control (`internal/cast`) |
| `github.com/hashicorp/mdns` | MIT | The search of the Chromecasts (`internal/cast`) |
| `github.com/miekg/dns` | BSD-3-Clause | Used by mdns |
| `golang.org/x/sync` | BSD-3-Clause | Used by goupnp |
| `golang.org/x/sys` | BSD-3-Clause | Used by fsnotify, and by the watch of the folders on Windows (`internal/watch`) |

## Other works

The archives of `internal/app/testdata/rar`, written by RAR itself, are test files of [rarfile](https://github.com/markokr/rarfile) (ISC, Marko Kreen).

The presentation page (`site/`) uses the font [Archivo](https://github.com/Omnibus-Type/Archivo) (SIL Open Font License 1.1, `site/fonts/OFL.txt`), which is not part of the application.

Film and series data: [TMDB](https://www.themoviedb.org). This product uses the TMDB API but is not endorsed or certified by TMDB.
