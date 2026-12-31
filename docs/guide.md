# Cinearr user guide

Everything about Cinearr in detail. For a quick overview, see the [README](../README.md).

- [How it works](#how-it-works)
- [Install, update and uninstall](#install-update-and-uninstall)
- [What you need](#what-you-need)
- [First launch](#first-launch)
- [Everyday use](#everyday-use)
- [Configuration reference](#configuration-reference)
- [Safety](#safety)
- [Troubleshooting](#troubleshooting)

## How it works

```mermaid
flowchart LR
    A[Discover<br/>TMDB] -->|add| B[Library<br/>films and series]
    B -->|automatic or<br/>manual search| C[Indexers<br/>Cardigann, Torznab, built-in]
    C --> D[Decision engine<br/>parser, profile, blocklist]
    D -->|best release| E[Safety check<br/>.torrent file list]
    E --> F[Torrent client<br/>yours or the integrated one]
    F -->|finished| G[Import<br/>checks, hard link]
    G --> H[Subtitles<br/>scored search]
    G --> I[Player<br/>Cinearr player, VLC, MPC-HC, mpv]
```

1. **Discover**: you search a film or a series on TMDB (title, title + year, or an IMDb link) and add it to your library. Adding downloads nothing.
2. **Search**: from its page you start an *automatic search* (Cinearr picks the best release) or a *manual search* (you see every result and choose). Your indexers are queried in parallel, by IMDb or TVDB id when the site supports it, otherwise by title.
3. **Decision**: every release name is parsed (title, year, season and episodes, quality, languages, group, edition) and checked against your quality profile. Refused releases show why.
4. **Safety**: the `.torrent` file list is inspected *before* the download; for magnet links, as soon as the client knows it.
5. **Download**: the release is sent to your torrent client (or downloaded by the [integrated one](#integrated-client-beta)) and followed every few seconds (progress, paused or stalled state, errors, torrents you delete in the client).
6. **Import**: when it is finished, the files are checked again, then hard-linked into your library (the torrent keeps seeding without using twice the disk space), copied or moved.
7. **Subtitles**: the missing languages are searched on your providers and the best one above your score threshold is saved next to the video (none for a film in its original version when that version is in your language).
8. **Play**: the *Play* button opens the film or the episode in your player, with your audio and subtitle languages. It can also be sent [to a television](#on-a-television).

## Install, update and uninstall

Your settings and your library are kept in a data folder of your user account, apart from the program: updating or reinstalling Cinearr never loses them.

| System | Data folder |
|---|---|
| Windows | `%APPDATA%\Cinearr` |
| macOS | `~/Library/Application Support/Cinearr` |
| Linux | `~/.config/cinearr` |

### Windows

- **Install**: run `Cinearr-Setup-X.Y.Z.exe`. Choose the folder (by default `%LOCALAPPDATA%\Programs\Cinearr`, no administrator rights needed), and tick *Create a desktop shortcut* if you want one. Cinearr appears in the Start Menu and in *Settings › Apps*.
- **Update**: when a new version is published, a small window at the bottom right offers it when Cinearr starts; it does not block anything. **Yes** opens *Settings › Data and diagnostics* with the updates already checked: click **Update now**. **No** hides it until the next start. To stop these offers, untick **Tell me when a new version is available** in the same place (Cinearr then never asks GitHub by itself). You can also, at any time, click **Check for updates** then **Update now** in *Settings › Data and diagnostics*, or run `update.exe` in the installation folder. It downloads the new installer from the releases page, checks it against `checksums.txt`, closes every running Cinearr with its window, installs the update and starts the new version: only its window is open afterwards. Its questions, the progress of the installation and the new window open in front of the other windows, as do those of `uninstall.exe`. A Cinearr window left open by a Cinearr that stopped is closed at the next launch.
- **Window**: Cinearr has a window of its own, whatever the browsers of the computer. It is drawn by WebView2, a component of Windows that Cinearr installs by itself when it is missing; when that is not possible, the interface opens in the default browser. The links to other sites always open in the default browser.
- **Taskbar**: to keep Cinearr in the taskbar, right-click its button then **Pin to taskbar**. Started again while it runs (pinned button, Start Menu, desktop shortcut), Cinearr brings its window forward instead of opening a second one. With a version installed before 0.6.3, install the update first so that the shortcuts get the identity of the window.
- **Uninstall**: run `uninstall.exe` in the installation folder: one window with **Uninstall** and **Cancel**, and a box to tick to delete the data folder too (settings, library lists, history, logs; the players Cinearr downloaded into it go with it, players installed otherwise are never touched). From *Settings › Apps*, Windows asks first, then Cinearr offers **Keep the data** or **Delete the data**. Your films, series and downloads are never deleted.
- Running the installer again while Cinearr is installed shows where it is, with buttons to run `update.exe` or `uninstall.exe`.
- **Portable version**: unzip `Cinearr-X.Y.Z-windows-x64-portable.zip` anywhere and run `cinearr.exe`. To keep the data next to the program (on a USB drive, for instance), create a folder named `data` beside it. To update, replace `cinearr.exe` only.

### macOS

Open the `.dmg` and drag **Cinearr** into **Applications**. The disk images of a new version are added to its release page a little after the Windows and Linux files (later when GitHub has no macOS machine available to build them); the release page says so until then. To update, download the new `.dmg` and replace the application; the small window that offers a new version when Cinearr starts (or **Check for updates** in the settings) tells you when there is one. To uninstall, move Cinearr to the Trash, and delete its data folder if you no longer need it.

### Linux

Extract the archive and run `./install.sh`: it asks for the folder (by default `~/.local/share/cinearr`), adds Cinearr to the applications menu, creates the `cinearr` command and, if you want, a desktop shortcut. In the installation folder:

- `./update.sh` downloads the latest version, checks it against `checksums.txt` and replaces the program and the files of the Cinearr player. After an update from a version without this player, run it once more: it then brings its files;
- `./uninstall.sh` removes Cinearr, keeping or deleting its data as you choose.

`update.sh` installs the stable versions only: a beta is installed by hand from its release page (see below).

### Beta versions

Beta versions bring the new features before their release, for testing; they may contain errors. Nothing changes for whoever stays on the stable version: Cinearr never offers a beta there.

- **Numbering**: a beta has the number of the coming version followed by `_` and a build number: `0.9.0_1`, `0.9.0_2`… When it is ready, the stable version comes out under the same number without the suffix (`0.9.0`). Order: `0.9.0_1` < `0.9.0_2` < `0.9.0` < `0.9.1_1`. The betas are marked *Pre-release* on the releases page, and Cinearr shows a *beta* tag next to its version.
- **Choosing the channel**: *Settings › Data and diagnostics › Version*, **Switch to the beta version** or **Back to the stable version**. A confirmation says what will be installed. With the Windows installer, the latest version of the chosen channel is installed by `update.exe`; elsewhere (portable version, macOS, Linux), the channel is saved and the release to install is given with a link. A beta installed by hand puts Cinearr on the beta channel.
- **On the beta channel**, the update notice, **Check for updates** and `update.exe` offer only newer betas, never the stable version: when the beta you use comes out as stable, you wait for the next beta. With no beta in progress, nothing is installed: *No beta in progress. You will be told about the next one.*
- **Back to the stable version** installs the latest stable version even when its number is lower than the beta you use (from `0.9.1_2` back to `0.9.0`, for instance); the confirmation says so.
- **Backup of the data**: before the first beta is installed, and before going back to an older version, Cinearr copies its data files (settings, library, series, history, blocklist, import lists, account, records of the cross-seed, state of the integrated client) into `backups/YYYY-MM-DD-HHMM-<version>` in the data folder; the 5 latest copies are kept. To restore one, quit Cinearr and copy its files back into the data folder.
- **Docker**: the betas are published with the tag `beta` (and their own number, `0.9.0_1`); `latest` and `0.9` never move for a beta. Set `CINEARR_TAG=beta` in the `.env` file, then `docker compose pull && docker compose up -d`; back to `latest` for the stable version.

### NAS and home server

The Docker image runs Cinearr on a server, used from a browser with a login: see [Docker](#docker).

## What you need

- **No key for the film information**: it comes from TMDB (information, posters and IMDb ids), and the official releases include a TMDB key. You can use a key of your own instead (see [Built-in keys](#built-in-keys)).
- **A torrent client with its web interface enabled**, or nothing with the [integrated client](#integrated-client-beta):

  | Client | Where | Default address |
  |---|---|---|
  | qBittorrent | *Tools › Options › Web UI* | `http://127.0.0.1:8080` |
  | Transmission | *Edit › Preferences › Remote* | `http://127.0.0.1:9091` |
  | Deluge | *Preferences › Plugins*: enable “WebUi” (password `deluge`) and “Label” | `http://127.0.0.1:8112` |
  | µTorrent | *Options › Preferences › Advanced › Web UI*, with an alternative listening port | `http://127.0.0.1:8080` |

- **Your sites (indexers)**: accounts on the private trackers you use, or nothing for public ones.
- **A video player**: the [Cinearr player](#cinearr-player) comes with Cinearr (Windows installer x64, macOS 15 or later, and Linux with mpv installed). Otherwise VLC, MPC-HC or mpv. If none is installed, Cinearr can install VLC or MPC-HC for you.

## First launch

The welcome screen opens on the motto of the project, *« Pour que la culture soit accessible au plus grand nombre »* (“so that culture is within everyone's reach”). A wizard then asks, step by step, for:

1. the **language** of the interface (the film pages follow it);
2. the **torrent client** (with a *Test* button);
3. the **films folder** and the **series folder** (ideally on the same disk as the downloads of the torrent client: imports are then instant hard links);
4. the **video player** (the Cinearr player when it is there, otherwise detected or installed for you);
5. your **indexers** (search the list of sites, enter your credentials, *Test* to check that the site answers, *Save*). The *Indexers* page lists them from the most preferred (priority 1) to the least (priority 50), then by name, with a *Private* tag on the private trackers;
6. the **subtitle providers** (optional).

When the wizard ends, the films and series folders are read and their videos are added to the library. Everything can be changed later in *Settings*, including the language of the film pages and a TMDB key of your own (*Settings › General*). A Cinearr built without a TMDB key asks for one in the wizard.

## Everyday use

### Discover

- Without a search, **Discover** shows rows of ten posters, numbered 1 to 10, for films or for series.
  - **Trending**: the top 10 of the week, then one row for each genre of TMDB, made of the most popular titles released in the last two months. Action and adventure films share one row.
  - **Popular**: the same genre rows, made of the most popular titles of all time that have enough votes.
  - Each genre row is its own search on TMDB, so a title of several genres appears in each of their rows; the animated titles and the documentaries are only in the row of their own genre. Every row has ten titles: when a genre has fewer recent (or well-voted) titles, its row is completed with titles of the last six months, then of the last year, then the most popular of the genre. Titles not yet released are left out. Scroll a row sideways to see all of it.
  - The last rows read are kept on the disk and shown as soon as the page opens. After six hours, they are read again in the background and the new ones appear at the next visit; after seven days, they are not used any more. The series are loaded in the background once the films are shown.
  - Each row appears as soon as TMDB has given its titles, starting from the top, while a wheel turns below the last one. A row that is late keeps its place, with its own wheel, and none of those shown moves. A row that could not be loaded shows its error and a *Retry* button, which asks only for the rows in error.
- **All the titles of a genre**: a click on the name of a row opens the page of the genre, whose list goes on as you scroll. **Back** returns to the row. The titles not yet released are left out, and the posters work as everywhere in Discover. Three orders:
  - *Popularity*, the one shown first: the order of TMDB, as in the rows.
  - *Rating*: the best rated first, among the titles that have enough votes: 1,000 for a film (500 for a documentary or a TV movie), 200 for a series. The order takes the number of votes into account, as on IMDb: a title rated 8.7 by 250 people comes after one rated 8.6 by 4,000. It follows `(v × R + m × C) / (v + m)`, where `R` is the rating of the title, `v` its number of votes, `C` the mean rating (6.6 for the films, 7.7 for the series) and `m` its weight (1,000 and 200 votes). The rating shown is always that of TMDB.
  - *Release date*: month by month, from the current one to the first titles of the genre; for a series, the date is that of its first episode. Each month shows its 20 titles with the most votes, among those that have at least 20. A month without any is left out.
  - By popularity and by rating, TMDB gives 10,000 titles of a genre at most. When it does not answer while you scroll, *Retry* goes on from where the list stopped.
- Type a title to search instead; clearing the search brings the rows back.
- **People**, the third tab, searches for a person by name: actor, director, writer, composer… Each result shows the portrait, the main job and a few known titles, which tells two people of the same name apart.
  - The page of a person lists their films and series by job, the main one first and the best known titles at the top, with the role or the job under each. *Films* and *Series* keep one kind only. The posters work as everywhere in Discover: preview, *Add*, tag of the titles already in the library.
  - The talk shows and the news programmes where the person is only a guest are left out.
  - Without a search, four rows of ten people are shown: actors, directors, composers and writers. Who wrote the novel that a film is made from is not one of its writers. **Trending** takes them from the credits of the films and series of the week; **Popular**, from those of the 200 films with the most votes, the people who come back most often first (a saga counts once). They are read again once a day, in the background; a click on a portrait opens the page of the person.
  - **All the people of a trade**: a click on the name of a row, in *Trending* or in *Popular*, opens the page of the trade, whose list goes on as you scroll. It starts with the people of the *Popular* row, then goes on with those of the next films, twenty films after twenty: the most popular come first, and there is no other order. Someone known for another trade, such as an actor who directs, comes with their second title in this one. **Back** returns to the row.
  - The people of a film are kept on the disk for a month. The first time, the page may take a few seconds, as TMDB limits the number of requests; they are read in the background once the *People* tab is open.
- The films, the series and the people that TMDB marks as pornographic are never proposed, in the rows, in the search nor on the page of a person, unless *Settings › General › Show adult content* is ticked (off by default). The library, the scan of the folders and the import lists do not depend on it.

### Films

- In **Discover**, search a film and click it to see its summary, then *Add to the library*. You stay in Discover to add other titles; the poster shows that the film is in the library, and a click on it opens its page.
- On the film page: **Automatic search** downloads the best release; **Manual search** lists every release of the film with its quality, size, seeds, indexer and, for refused ones, the reasons. *Download* sends one, *Download anyway* sends a refused one. Results of other films (some sites answer unknown titles with unrelated releases) are left out, and so are those whose name cannot be read: **Show discarded results**, at the top of the list, adds them at the end with the reason. The number beside each site counts its releases in the list.
- Your sites are searched by IMDb id **and** by the local, English and original titles, so that a French film is also found under its English title.
- A title with accents is searched without them (`Amelie 2001`), as release names rarely have accents and many sites do not find `Amelie` with `Amélie`, and also as written (`Amélie 2001`) for the sites that index the accented names. The same goes for series.
- The release names some sites send damaged are repaired before they are shown and ranked: HTML codes (`Am&eacute;lie`), accents read in the wrong encoding (`AmÃ©lie`) and escaped quotes (`d\'Amélie`) become `Amélie` and `d'Amélie`.
- **Manual search** shows a *Score* column: the higher, the better ranked (quality, revision, languages, preferred terms, seeds); hover a score for its detail, see [Release score](#release-score). Under the name of a release, two tags have a note when you hover them: the name of its *uploader*, the group that made it, and *freeleech*, a download that the site does not count, so that your ratio does not drop. A release without any language tag, or marked `VO`, is taken to be in the original language of the film, and a MULTi release (`MULTi`, `[MULTi]`, `MULTi-GROUP`…) to contain the languages chosen in the profile.
- **HDR**: tags next to the quality tell which format the image uses: `HDR`, `HDR10`, `HDR10+`, `HLG`, `Dolby Vision`, or two of them (`Dolby Vision` and `HDR10`). None is shown for an ordinary image (SDR). An HDR image needs an HDR screen. *Dolby Vision* alone also needs a screen and a player that support it: without them, the colours may be wrong. In the manual search and in the details of a download, the tags come from the name of the release. On the page of a film and on the episodes, they come from the video itself (MKV and MP4), or from the name of the release when the video says nothing of its colours; `HDR10+` always comes from the name. They change neither the score nor the choice of a release.
- **Manual search** shows the releases as soon as each indexer answers, without waiting for the slowest one; *Searching on N indexers…* under the list tells how many are still searching. Each new answer is ranked into the list, but the list does not change while the pointer is on it (a line above it says how many new results wait), so a row does not move under a click: the new results come when the pointer leaves the list. Closing the window stops the search.
- **Private indexers**: every indexer is searched, private trackers included, but the releases of the private trackers are only shown when you tick **Private indexers** at the top of the results (the switch shows when at least one private tracker answered, with the number of its results). They then take their place in the list, ranked with the others, and carry a *Private* tag. This keeps your ratio on the private trackers for the titles the public sites do not have. A release found both on a public site and on a private tracker is shown once, from the public site. The automatic search uses every indexer, private ones included. A Cardigann site is private by its definition; a Torznab feed is private when *Private tracker* is ticked in its settings.
- Once downloaded: **Play**, **Search subtitles**, **Open the folder**, or **Search for a better release** (upgrades follow your quality profile). When the film has subtitles, a list next to **Play** chooses the one active at the launch, or none: the subtitle files first, then the subtitle tracks inside the video (*in the video*, with the name the release gave them, such as *Français (forcés)*); it starts on a file in your preferred language, else on a full track inside the video in that language. The other subtitles stay available in the player's menu during playback. The choice applies to the Cinearr player, VLC, mpv and MPC-HC (MPC-HC cannot be told which track inside the video to show, so those tracks are not in the list with it; with MPC-HC, *No subtitles* passes no file but the player may still show one of the same name by itself). The player opens in front of the other windows.
- The film page shows the cast and the crew with their photos. A click on a portrait opens a menu: **Discover their films and series** opens the page of the person in Discover, and **View the Wikipedia page** opens it in your browser, in the language of the interface, else in English. The second entry is not there when Wikipedia has no page in these languages. The portraits of the episodes have the same menu.

### Series

- In **Discover**, switch to **Series**, search a series and add it: all its seasons and episodes appear, nothing is downloaded. As for films, you stay in Discover.
- On the series page, choose a season, tick the episodes you want (or **Whole season**) and click **Automatic search**.
  - When every missing episode of a season is ticked, the season is searched first and a **season pack** is taken if one is acceptable; the remaining episodes are then searched one by one.
  - A release containing missing episodes you did not tick is refused, so nothing unwanted is downloaded.
- **Manual search** works on one ticked episode (each row also has its own button); **Season packs** runs a manual search for the whole season.
- **Animes and soaps** (Japanese animation and *Soap* genre on TMDB) are often named by the number of the episode since the first one. The search of an episode is then made by season (`Title S09E11`) and by number (`Title 2031`), and for the animes with the Japanese title in Latin letters too (*Shingeki no Kyojin*). A release without a season is accepted only when the number that follows the title is that of the episode; the file is placed in its season as usual.
- Each downloaded episode has **Play** and **Subtitles** buttons. The arrow at the end of a row unfolds the episode: summary, cast and crew with photos, its subtitles with the list to choose the one active at the launch (or none), and buttons to search subtitles, open your own subtitle sites or add a subtitle file.
- The first time episodes are downloaded, Cinearr asks where to store the series if no folder was chosen.
- Episodes are stored as `Series/Twin Peaks (1990)/Season 02/Twin Peaks - S02E01 - Episode title [Bluray-1080p].mkv`, and series still on the air are refreshed once a day so that new episodes appear.

### Library and downloads

- **Library** has two tabs, *Films* and *Series*, with filters (available, not watched, in progress, wanted, failed, missing episodes, complete) and a text filter.
- **Watched films and episodes**: **Mark as watched** on the page of a film, the check mark on the row of an episode, or **Mark the season as watched**; the same button takes the mark away. The poster of a watched film carries a check mark, and that of a series the number of episodes not watched yet. With the [Cinearr player](#cinearr-player) and [on a television](#on-a-television), a film or an episode is marked by itself once 90 % of its duration is reached, provided that it was really played for at least 3 minutes (a quarter of the duration for a short film), in one or several times; *Settings › Player* turns this off. The mark is only shown: nothing is deleted, downloaded or stopped because of it. It stays when a better release takes the place of the file.
- The **sort** button, left of the text filter, orders the films or series. It combines with the filters.
  - The sorts: *Alphabetical order*, *By date added*, *By genre*, *By decade of release*, *By country of origin*.
  - The genre, the decade (the 1990s, the 2000s…) and the country group the titles under headings, with the number of titles of each. A title counts under its first genre and its first country of origin; titles without one come last.
  - The first choice of a sort puts the newest first for the date added and the decade, and A to Z for the others; choosing the same sort again reverses it.
  - *No sort*, at the top of the list, comes back to the usual order (the last added first). Without a sort, the button shows its icon only; with one, it shows the sort and its direction.
- The button with the refresh icon, next to the sort, updates the library (see below).
- **Downloads** shows every torrent in one table: the downloads of the films and episodes, and, with the integrated client, the torrents it seeds. Columns: name (title, then release), size, progress, status, seeds, peers, down and up speeds, time left (`∞` when unknown), *Shared* (the total amount sent for this torrent, `0` when nothing was sent yet), ratio and *Indexer* (the site the torrent comes from). *Seeds* and *Peers* give the number connected, then the number announced by the trackers in brackets: `3 (120)`. A dash means that the value is not known (the torrent client does not give it), or that the torrent is not running. The filters above the table count the torrents of each state. A click on a header sorts by that column (by indexer, the torrents of a site are together), a second one reverses the order, a third one gives the default order back (in progress first, then the most recent); the sort is remembered. A click on a row opens its details: *General* (dates, folder, indexer, amounts received and sent), *Files*, and *Trackers* (their site only: the rest of the address holds your passkey). In a narrow window, the amount shared and the ratio are left out first, then the up speed (shown under the down speed), the size, the time left and the indexer, then each row becomes a card. **Cancel** removes the torrent; ticking *Also blocklist this release* prevents it from being downloaded again. A torrent client that does not answer is shown in the side bar; its error appears when a download is sent to it.
- **Releases in RAR archives**, in one or several files (`film.rar` and `film.r00`, or `film.part01.rar`): the import extracts the video and its subtitles to the library, and nothing else; the page and *Downloads* show *Extracting…* meanwhile. The archives stay in the download folder and the torrent goes on seeding, whatever the import mode. Such a release takes its size twice, is not played before the end of the download, and is not a source of the [cross-seed](#cross-seed). A damaged archive or a missing volume is an import error, with nothing added to the library. To refuse these releases, add `.rar` to the extensions of *Settings › Library › Import checks*.
- **An import that fails** says why on the page of the film or of the episode, and Cinearr tries it again every five minutes, without a new download.
  - *Cinearr cannot write in the folder…*, *cannot read…* or *cannot replace the file…*: your user account (with Docker, the one of the container) has no right on the folder or the file named. Give it that right in the system.
  - *The file … is used by another program* (Windows): a player has the old film open, for instance. Close it.
  - What the system said is in *Activity › Log*.
- A torrent you delete directly in your client is noticed after about a minute: the film or the episodes go back to *Wanted*.

### Files added by hand and folder changes

- Cinearr reads the films and series folders **at each launch**, and when you click **Update the library** (the refresh icon in *Library*, or the button of *Settings › Library*). Films in a `Title (Year)` folder or directly in the films folder, and series in one folder per series (`Twin Peaks (1990)/…S02E01…`), are identified with TMDB and added to the library with their file; subtitle files next to a video (`Film.fr.srt`) are picked up too, and again each time the page of the film or series opens. A subtitle downloaded or added from Cinearr appears at once in the list next to **Play**. Files that disappeared are detached (the film goes back to *Wanted*), unless their disk is not reachable. Videos that cannot be identified are listed: naming them `Title (Year)` helps.
- **While it runs, Cinearr watches these folders**: a film, an episode or a subtitle that you add, rename or delete there is taken into account by itself, a few seconds after the copy is finished. Only the folder of that film or that series is read, by the same rules.
  - What another computer changes in a **network folder** (SMB, NFS) is not told to this one: it is seen at the next launch, or with **Update the library**. Cinearr installed on the NAS itself sees it at once.
  - **Linux** limits the number of folders that are watched, and **macOS** the number of files. When the library has more, *Activity › Log* says so, and the changes in the other folders are seen at the next launch, or with **Update the library**. On Linux, the limit is `fs.inotify.max_user_watches` (`sysctl`).
  - **Windows** may refuse to eject a USB disk that holds the library, or to rename a folder above it, while Cinearr is open: close Cinearr first.
- **A disk that is unplugged changes nothing**: the library is left as it is, also when the folder of the disk stays there, empty. What changed meanwhile is read when the disk is back.
- At each update, the name of the folder of each film (or the name of the file, for a film directly in the films folder) is checked against the film it is linked to.
  - When the name gives another year (more than one year away), Cinearr looks for the film of that title and year, and the file goes to it. This catches a film found under the wrong title: a folder `Ubu roi` taken for the 1974 film and renamed `Ubu roi (1965)` goes to the 1965 film at the next update. A TMDB id written in the name (`{tmdb-603}`) goes to that film directly.
  - The film the file was linked to leaves the library when the scan had added it for this file only. When you had added it yourself, it stays as *Wanted*, with a message.
  - When no film has that title and year, the file stays where it is, and the report of the update says so.
  - A folder whose title is not one of the titles of its film moves the file only to a film of exactly that title.
- The scan skips what is not part of the library: hidden folders, recycle bins (`$RECYCLE.BIN`, `#recycle`, `@Recycle`), system folders (`System Volume Information`, `lost+found`), NAS thumbnails (`@eaDir`, `.@__thumb`), bonus folders inside a film or series folder (`Extras`, `Featurettes`, `Trailers`, `Behind The Scenes`…), bonus videos named the Plex way (`Film-trailer.mkv`) and samples.
- What makes a film part of the library is its entry in `library.json` (series: `series.json`), created when you add it or when the scan finds it; the entry keeps the path of its file once there is one.
- When you change the films or series folder in the settings, the paths stored in the library are rewritten to the new folder. Files are not moved: move them yourself once the settings are saved, and not before, or their films would go back to *Wanted*.
- Subtitles are always saved next to the video, in the folder of the film or of the season.
- **Subtitles found by Cinearr**: the *Subtitles* card of a film (and the panel of an episode) lists every subtitle Cinearr knows, with where it comes from:
  - the **tracks inside the video** (MKV and MP4 files), with their language, their name and the *forced* and *HI* flags; a language already inside the video counts as present for the automatic subtitle search, except a forced track;
  - the **files of the release**: at import, the subtitle files that came with the download (named after the video, in a `Subs` folder, or for a season pack the files of each episode) are copied next to the video, converted to UTF-8 (*from the release*);
  - the **files added by hand** next to the video, whatever the way the language is written (`Film.fr.srt`, `Film.French.srt`, `Film.fre.forced.srt`, `Film.pt-BR.srt`), and those of a `Subs` folder when the folder holds that video only (*added from a file*). When the name gives no language, it is read in the text of the subtitle (about twenty languages); a language that cannot be told is shown as *?*.
- A subtitle downloaded from a provider whose text is clearly in another language than the one the site announced is saved under the language of its text.
- If `library.json` or `series.json` cannot be read (damaged disk, file cut, edited by hand), Cinearr starts anyway: the damaged file is kept aside as `library.json.unreadable-<date>`, the entries still readable are kept, and the scan of the launch rebuilds the rest from the films and series folders. Films that were only *Wanted* (no file yet) can only come back from the readable part. The history shows what happened.
- **Folder checks**: Cinearr refuses as films or series folder the root of the system disk, a system folder (`C:\Windows`, `Program Files`, `/usr`…), your home folder itself, its own data or program folder, the same folder for films and series (or one inside the other), and a folder that contains the download folder of the torrent client (the scan would read unfinished downloads). Folder names with accents or other letters (`Séries`, `Filmes de ação`) are kept as they are; a path holding an unreadable character (`S�ries`, left by an old version or another program) is refused with a message asking to choose the folder again. The names of the files Cinearr creates are cleaned of the characters and names Windows does not accept (`CON`, `NUL`, `?`, `:`…).
- **Recycle bin**: files removed from the library or replaced by a better release go to the hidden folder `.cinearr-recycle` at the root of the films or series folder (one subfolder per day) and are erased after 7 days (*Settings › Recycle bin*; 0 deletes at once). The *Recycle bin* tab of the settings lists what the bins of the films and series folders hold, a video together with the subtitles that went with it: its name, its folder, its size and the day it went to the bin, with the total size at the top. Tick items then **Delete the selection**, or **Empty the recycle bin**, to delete them for good before the delay; a confirmation gives their number and the space freed. Only the content of the `.cinearr-recycle` folders can be deleted there. The file that a better release replaces leaves the library only once the new one is complete there: an import that fails changes nothing.
- **Restore from the recycle bin**: tick films or episodes in *Settings › Recycle bin*, then **Restore**. The video and the subtitles that left with it go back to their place, and the title comes back to the library if it was removed from it.
  - **When the title has another version in the library**, a window lists each one with its two versions before anything is moved. **Replace and restore** makes the two versions change places: the one of the recycle bin goes back to the library, the current one goes to the recycle bin. **Restore only the others** leaves these titles as they are.
  - A version that is alone in the recycle bin takes over the subtitles of the current one, as a better release does.
  - With the recycle bin disabled (0 days), the current version is deleted for good; the window says so.
  - Of several versions of the same title, one is to be chosen.
  - A title that cannot be restored is named with the reason, and its files stay where they were: a folder without the right to write, a file open in another program (Windows), a film that TMDB no longer finds.
- Without an internet connection, the library, the files and playback keep working, and Discover shows the last rows read; posters, cast photos, searches and subtitles need the network.

### Activity

- **History**: every addition, grab, import, failure, subtitle and playback.
- **Blocklist**: the releases that will never be downloaded again (dangerous content, failure, or your choice), with a button to remove an entry.
- **Cross-seed**, only while the [cross-seed](#cross-seed) is on: the result of each search.
- **Log**: the live log, with an *Errors only* filter.

### Starting again from scratch

*Settings › Data and diagnostics › Reset Cinearr* erases every setting (TMDB key, torrent client, folders, indexers, subtitle providers, import lists, player, language), the lists of films and series of the library, the history and the blocklist, then starts the wizard again. **No file is ever deleted**: at the end of the wizard, the films and series of the folders you choose are added to the library again. An option also deletes the players Cinearr installed.

## Configuration reference

Settings are grouped in tabs: *General*, *Torrent client*, *Library*, *Recycle bin*, *Lists*, *Quality*, *Subtitles*, *Player*, *Data and diagnostics*. Changes are kept from one tab to another until you click **Save**. Leaving the settings with changes not saved is refused: a red box at the bottom right offers **Save** or **Discard the changes**, and shakes at each new attempt.

Posters are those of the original version of each film or series (an American film keeps its American poster, a Japanese one its Japanese poster), or a poster without text when TMDB has none; titles, summaries and genres stay in the language of the pages.

### Import lists

*Settings › Lists* fills the library from lists, as the import lists of Radarr and Sonarr do. **Add a list**, choose its kind, fill in its settings, **Test** it, then **Add**: the list is read at once, then again every 24 hours (*Read the lists again every*, from 6 to 168 hours), and **Read now** reads it whenever you want. Each list shows when it was last read, its number of titles, how many it added, and the titles TMDB does not know (hover to see them).

| Kind | What it reads | Needs |
|---|---|---|
| Letterboxd | The watchlist, a list or the films of a member (`https://letterboxd.com/name/watchlist/`, `…/name/list/my-list/`, or just the user name for the watchlist) | A public list |
| Trakt | The watchlist or a list of a member (public profile), or the popular, trending or anticipated films or series | A Client ID: on trakt.tv, *Settings › Your API Apps › New application* (redirect URI `urn:ietf:wg:oauth:2.0:oob`) |
| TMDB | A list, a collection, the films of a person (as actor or director), of a company or of a keyword, the popular, top rated, upcoming or now playing films, the popular, top rated or on the air series | The number or the address of the list, collection, person… |
| RSS feed | Any feed with TMDB or IMDb ids or titles with their year: the Plex watchlist (*app.plex.tv › Settings › Watchlist › RSS feed*), the diary of a Letterboxd member (`https://letterboxd.com/name/rss/`)… | Its address |
| JSON list | A JSON list at any address, as the custom lists of Radarr and Sonarr: objects with `tmdbId` (or `id`), `imdbId`, `tvdbId`, or `title` and `year` | Its address |
| StevenLu | The popular films of the StevenLu list | Nothing |
| Radarr, Sonarr | The films of another Radarr, the series of another Sonarr | Its address and API key |

- Every title of a list is added to the library (films as *Wanted*, series without any episode asked), then only its new titles at each reading. **A title you delete from the library is not added again** by the list. Removing a list from the settings keeps the titles it added.
- **Search the films as soon as they are added** (in the settings of a list) starts the automatic search of each film added, one after the other. Series are always added without a search: choose their episodes on their page.
- Titles are matched on TMDB by their id when the list gives one (TMDB, IMDb or TheTVDB), otherwise by their title and year. The history shows each addition (*added to the library from the list …*); beyond 20 at once, one line counts the others.
- **Import a file** adds once the titles of a CSV file: the export of Letterboxd (*Settings › Data › Export your data*: `watchlist.csv`, `watched.csv`, or a file of the `lists` folder), the export of an IMDb list, watchlist or ratings, or any table whose first line names its columns (`Title` or `Name`, `Year`, `IMDb`/`Const`, `TMDB`…; commas, semicolons or tabs). The file itself is not kept.
- Not supported, because they need a sign-in through the site or a server of the Radarr project: Plex watchlist by account (use its RSS feed), Simkl, MyAnimeList, AniList, IMDb lists by address (use their CSV export), the TMDB lists of an account.

### Torrent client

Cinearr uses the client selected last. The address, account and folder of each client are kept: if you select another client, then come back to the first one, its settings are still there, even after saving. A client you never configured starts from its default address.

**Tags and labels.** The torrents sent by Cinearr get the category of the settings (`cinearr` by default) and, in qBittorrent, a tag that names their film or series (`cinearr-27205`, `cinearr-tv-1920`). They also get a label naming the indexer they come from: `indexer:<name>` for a public site, `private-indexer:<name>` for a private tracker (in the language of the interface: `indexeur:<name>` and `indexeur-privé:<name>` in French), so that the client shows at a glance which torrents must keep seeding. Commas, which a label cannot hold, are removed from the name. qBittorrent and Transmission 4 or later show this label; Deluge and µTorrent take a single label, the category. Torrents sent before version 0.6.4 keep their tags.

### Integrated client (beta)

Instead of a torrent client of your own, Cinearr can download by itself: in *Settings › Torrent client*, choose **Integrated (beta)**. No other program, address or account is needed.

- **One download at a time.** As on a game store, the torrents wait in a queue and download one after the other, so that only one of them writes to the disk at a time. A download that receives nothing for 10 minutes gives its turn to the next one and goes back to the end of the queue. The finished torrents keep seeding while the next one downloads (they only read their files).
- **What it takes**: `.torrent` files and magnet links, with or without a tracker.
- **Each torrent has its own files.** When another torrent, or the library, already has a file of the same name at the same place, the download is saved in a folder of its own inside the download folder, whose name is the start of its hash (`a1b2c3d4`); *General*, in the details of the torrent, shows it. Neither the first torrent nor the library changes, and removing one of the two with its files leaves the other.
- **Finding peers**: the trackers of the torrent and, for a public torrent, the peers already connected, which tell each other whom they know, and the **DHT**, the network in which the clients find each other without a tracker. *Find peers without a tracker (DHT)* turns it off. The top of the *Downloads* page gives the number of nodes it knows, and the *Trackers* tab of a torrent the peers it gave. A magnet link for which no peer is found stays in *Fetching metadata*, then gives its turn to the next download after 10 minutes.
- **Private torrents** are only told to their trackers: neither the DHT nor any other peer ever hears of them, since a tracker can ban an account for it. This goes for the torrents marked private and for everything that comes from an indexer with the *Private* tag. A magnet link of a private site that names no tracker is therefore refused.
- **Settings**: the download folder (the files are imported into the library from there, by hard link, copy or move as for the other clients), the listening port, download and upload limits in KiB/s (0 = no limit), and the seeding rules: a ratio and a duration in minutes (-1 = unlimited; a ratio of 1 by default). *Sequential download* downloads the pieces in order, to start watching before the end.
- **Notify me when a download is finished** (installed Windows version, not ticked by default): a Windows notification, *Ready to watch*, once the film, the episode or the season is in the library. There is one for each download, and none for an import that fails. Windows shows it by its own settings, sound and *Do not disturb* included. A click opens the page of the title in Cinearr. The box is not shown in the portable version: Windows only shows the notifications of the programs that it knows, by the shortcut that the installer creates in the Start menu.
- **Open the port automatically**, ticked by default: Cinearr asks your router to open the listening port, in TCP and UDP, so that more peers can reach it (UPnP, then NAT-PMP and PCP). The top of the *Downloads* page then shows *port 51420 open*. The opening is renewed while Cinearr runs and withdrawn when it closes, when the box is unticked, when the port changes, when the downloads go through the proxy or when you choose another torrent client. If the port is already taken by another device, another one is opened and given to the peers; the opening of the other device is never touched. When the page only shows *listening on port 51420*, the router did not open the port, or it has no public address of its own (behind another router, or an address shared by the internet provider): turn UPnP on in its settings, or open the port there by hand, in TCP and UDP. The log says what the router answered. The Docker image needs the network of the host for it (`network_mode: host`).
- **Encryption** of the connections with the peers: *Preferred* (encrypted when the other client can, in clear otherwise), *Required* (encrypted, or no connection: fewer peers) or *Turned off*. It gets around some filtering by internet providers; it does **not** hide your IP address from the peers nor from the trackers, which only a VPN does.
- **µTP**: Cinearr calls the peers over TCP, then over µTP when TCP does not answer, and accepts both. µTP uses the UDP port of the same number; it reaches the peers whose TCP port is closed, and slows down by itself when your connection is needed for something else. *Also connect to the peers over µTP* turns it off.
- **VPN**: tick *Downloads through the proxy (VPN) of Settings › General* (or *Also the downloads of the integrated client* in the *Proxy (VPN)* card). The trackers and the peers are then reached through the proxy of your VPN (SOCKS5 recommended; an HTTP proxy works only if it accepts tunnels to any port). If the proxy fails, the downloads stop instead of leaving without it. Through the proxy, no other peer can call Cinearr, and everything that uses UDP is stopped, since it would reveal your address: the DHT, µTP and the UDP trackers. The router is no longer asked to open the port either. The downloads can be slower, and a magnet link without a tracker is refused.
- **The *Downloads* page** (see [Library and downloads](#library-and-downloads)) also gives the place of each torrent in the queue and, at the top, the listening port, *open* when the router opened it (or the proxy) and the space that can be freed. The buttons of a row pause or resume a torrent, download a waiting one now (the current download goes back to the queue, right after it), stop or resume seeding, and remove a torrent, with its downloaded files only if you tick it (only the files of that torrent, in the download folder: the library is never touched). The error of a torrent, or of its trackers while it finds nobody, appears under its row.
- **Delete the sharing files.** The details of a finished torrent imported into the library say what its files take: *Same file as the library (no extra space)* with a hard link (the default, when the download folder and the library are on the same disk: deleting them only stops the seeding), or *Separate copy: X freeable* when the import made a copy (another disk, or the copy mode). The top of the page gives the total space that can be freed. Its button **Delete the sharing files** (the bin) removes the torrent and its files from the download folder; the film or the episode stays in the library and can still be played. The confirmation says first whether it frees space and how much, and reminds you, for a private tracker, that your ratio stops growing there. Never a file of the library is deleted: not a file that is the one of a film or an episode (even with the download folder inside the library), not a file of a library folder. With the move mode, nothing stays in the download folder after the import.
- It runs only while Cinearr is open. When Cinearr starts again, the torrents go on where they were: the pieces already checked are kept, and the files are checked again if they changed in between.

### Cross-seed

An option of *Settings › Torrent client*, **off by default**: the films and episodes Cinearr has downloaded for the library are also shared on other trackers you choose. It never downloads anything: it adds the same release, found on those trackers, over the files already there.

- **While the option is off, nothing changes**: no search, no request to the trackers, no file or folder created, no category or label in the torrent client, no entry in the history, no tab in *Activity*, nothing on the pages of the films and series. Its section of the settings is all there is.
- **The titles concerned** are only the films and episodes downloaded by Cinearr and still seeding in the torrent client. The files added to the library by hand, those extracted from archives, and those whose torrent has left the client or has finished seeding, are not.
- **Choosing the trackers**: once the option is ticked, the indexers are listed with a box each; none is ticked by default. *Tick the private trackers* ticks those at once. A public tracker can be ticked too, though it is of little use there.
- **Private trackers and the integrated client**: many private trackers only accept the torrent clients they have approved. The integrated client announces itself as Cinearr, never as another client: such a tracker may refuse it, or sanction the account. The refusal concerns the client, not your connection: the same tracker works with a client it accepts, qBittorrent for instance. Check its rules first; the settings remind you of it when a private tracker is ticked with the integrated client.
- **When**: after each import of a film or an episode downloaded by Cinearr, with **Find where to share** on the page of a film or in the toolbar of a season, and, with *Also look for the downloads imported before*, for the library already imported: at most 50 torrents a day, the most recent first. The tracker the download comes from is not searched. A torrent searched on a tracker is not searched there again for 30 days, except with the button. A search that fails (site down, account refused) does not count as made: it is made again after an hour, then less and less often, up to once a day, and never while the site is paused after repeated failures.
- **Only the same files**: a result is only fetched when its size is the size of the torrent to the byte (a site that gives rounded sizes finds nothing). Its `.torrent` goes through the same safety check as a download, then it must hold the same number of files, of the same sizes, at the same places; only the name of its folder (or of its single file) may differ. Padding files are left out. Anything else is refused.
- **Added without downloading**: the torrent is added paused over the folder of the source, checked, and started only when its data are complete; otherwise it is removed at once, without its data, and the history says *Cross-seed abandoned on … : different data*. The integrated client checks every piece before adding it, and its cross-seeds never ask a piece to the peers: if a file changes, the cross-seed stops and is removed. A torrent named otherwise seeds from **hard links** made in `cross-seed/<tracker>/` of the download folder (on the same disk; otherwise it is left, never copied).
- **Clients**: the integrated client, qBittorrent, Transmission and Deluge. µTorrent is not supported (its interface cannot set the folder of a torrent). In qBittorrent, Transmission 4 and Deluge (with its Label plugin), the cross-seeds have the category or label `cinearr-cross-seed` and the label of their tracker. The import mode **Move** turns the cross-seed off: the files leave the download folder at the import.
- **Afterwards**: the page of the film (or of the series) shows *Also seeded on:* with each tracker, its state and its ratio when the client gives it, and a button to remove it. *Tracker error* means that the tracker refuses the torrent or does not answer: what it says is given below, and nothing is counted there meanwhile. The cross-seed stays in the client, which asks the tracker again from time to time. The cross-seeds do not appear in *Downloads*. They follow the seeding rules of the client, and go with their source: end of its seeding, film or episode deleted or replaced by a better release, torrent removed from the client. Removing a cross-seed never touches its source nor its data; its hard links are removed with it.
- **What the searches gave**: *Activity › Cross-seed* has a line for each torrent searched, the most recent first (the last 200), with the result of each tracker ticked: added, already present, no result, results of another size, other files, refused by the safety check, `.torrent` file not fetched, hard links impossible, different data after the check, error of the site with the time of the next attempt, or skipped (tracker the file comes from, already searched, indexer disabled). When nothing could be searched, the line says why. The top of the tab gives the searches running and waiting, and the number of films and episodes concerned or not. The result of a search started with **Find where to share** also appears on the page of the film or of the series.
- **Turning it off**: no search is made any more, and Cinearr offers to remove the cross-seeds already added. Kept, they go on seeding until their source goes.
- The records are in `crossseeds.json` and `crossseed-reports.json` in the data folder.

### Languages

The interface is available in English, French, Spanish, Italian, German, Portuguese (Portugal) and Portuguese (Brazil). On Windows, the updater and the uninstaller follow the language of the system.

*Settings › General* has two languages: the one of the interface and the one of the film and series pages (titles, summaries, episode names, from TMDB). When you change the language of the interface, the pages follow it if they were in the same language, and the new language comes first in the subtitle languages (*Settings › Subtitles*), the others staying after it: `en` becomes `fr, en` when you switch to French. When the language of the pages changes, every film and series of your library is reloaded in the background in the new language, with no restart; the *Library* page shows the progress.

### Proxy (VPN)

Some torrent sites are blocked in some countries (in France, by the DNS of the internet providers). *Settings › General › Proxy (VPN)* sends Cinearr's requests through an HTTP or SOCKS5 proxy. Most VPN services provide one (address, port, user name and password in their member area).

- **What goes through it**: the searches on the indexers and the `.torrent` downloads; optionally TMDB and the subtitle providers too. Local addresses (the torrent client, Jackett or Prowlarr on your network, `localhost`, `192.168.…`, names without a dot) are always reached directly.
- **Site names are resolved by the proxy**, so a site hidden by the DNS of your provider is reached.
- **One site at a time**: an indexer can be excluded in its settings (*Connect directly, without the proxy*), for private trackers that refuse VPN addresses.
- **Test the proxy** shows the address and the country the sites see, compared with your own.
- The proxy only concerns Cinearr. **The downloads themselves are made by your torrent client**: to protect them, set the VPN (or its proxy) in the client, for instance qBittorrent's *Options › Connection › Proxy* or its network interface binding. If a VPN application already protects the whole computer, nothing has to be set in Cinearr.

### Built-in indexers

Most sites of the list are YAML definitions of the Prowlarr project, downloaded and updated automatically. A few sites have no such definition because Prowlarr handles them in its own code: Cinearr includes them, ported from Prowlarr, with a *Built-in* tag in the list of sites. The **Test** button of each site of the list tries it with its default settings, without adding it nor leaving the list: a site that needs an account or a key fails until they are entered in its settings.

| Site | Fields |
|---|---|
| Xthor | Passkey (profile page of the site). Options: audio language, VF2 search with VFF or VFQ, replacement of MULTI, VOSTFR and SUBFRENCH in the names, anime episodes searched as EXXX, number of pages. |
| Anidex | None: public site of animes, series only. Options: authorised torrents only, languages. |
| Anidub | User name and password of a free account: Russian tracker of dubbed animes and Asian series. Its names give the number of episodes out of the total (`[28 из 28]`), neither a season nor an episode: Cinearr does not recognise its series, only the films whose name gives the year. |
| AvistaZ, PrivateHD, CinemaZ, ExoticaZ, AnimeZ | User name, password and PID (*My Account* or *My Profile* page of the site). The API of these sites is available from the Member rank. |
| BeyondHD | API key and RSS key (profile of the site). Options: freeleech, Limited UL, Refund or Rewind releases only, types of releases. |
| BroadcasTheNet | API key. Series only; the API allows 150 requests an hour. |
| FileList.io | User name and passkey. Option: freeleech only. |
| HDBits | User name and passkey. Options: codecs, mediums, origins, freeleech only, file names of the torrents as titles. |
| IPTorrents | Session cookie and user agent of the browser (see below). Options: freeleech only, order of the results. The *Torrents - Category column* option of the site must be set to *Icons*. |
| Knaben | None: a public search engine over many torrent sites, without an account. Its magnet links are used rather than the links to the other sites. |
| PassThePopcorn | API user and API key (profile of the site). Films only. Options: freeleech only, Golden Popcorn only. |
| RuTracker.org | User name and password of a free account; the address is `rutracker.org` or `rutracker.net`. Options: Russian letters removed from the titles, magnet links instead of the `.torrent` files, RUS added to the titles, first or all tags moved to the end of the title (see below). |
| SubsPlease | None: public site of animes subtitled in English, the day they are broadcast. It does not give the number of seeds (1 is shown), nor always the size (then estimated from the resolution). |
| Toloka.to | User name and password of a free account: Ukrainian tracker. Options: freeleech only, Cyrillic letters removed from the titles (ticked by default). |
| TorrentDay | Session cookie of the browser (see below). Option: freeleech only. |
| TorrentsCSV | None: a public search engine over a shared list of torrents, without an account. It gives no category: the releases are recognised by their name. The searches need at least three characters. |
| UniOtaku | User name and password of a free account: Brazilian tracker of animes and Asian series. Option: freeleech only. It is searched by title only and gives no date: the one shown is the time of the search. |

For IPTorrents and TorrentDay, sign in to the site in your browser, open its developer tools (F12), reload the page and copy the value of the `Cookie` header of the request to the site; for IPTorrents, copy the `User-Agent` header too. When the session ends, the search says so and the cookie must be copied again.

For RuTracker, Toloka, Anidub and UniOtaku, Cinearr signs in at the first search and again when the session has expired. A login refused by the site, because of a wrong password or of a captcha, is shown with its message, in the language of the site: after a captcha, sign in once in your browser, then try again.

The names of the torrents of RuTracker start with the Russian title: for the series, tick *Remove the Russian letters from the titles*, otherwise they are not recognised. *Add RUS to the titles* marks every release as Russian, including those that only have the original language.

They are searched like the other sites: by IMDb or TMDB id when the site allows it, then by title, with the same priority, proxy, pauses and ranking. Their requests are spaced as Prowlarr spaces them (for instance 2.5 s for Xthor, 4 s for PassThePopcorn, 5 s for BroadcasTheNet, 6.1 s for the AvistaZ family). A series search skips the sites for films only, and a film search the sites for series only. These indexers have not been tested on real accounts: if one fails, the error is shown in the notification and the log. The *Generic Torznab* entry, through Jackett or Prowlarr, remains an alternative.

### Export and import of the indexers

Two buttons of the *Indexers* page take the indexers to another installation of Cinearr, or to an application that uses the same [file format](indexer-list.md).

- **Export the list** saves all the indexers, those disabled included, with their address, their priority and their settings, in a file of your downloads folder. This file holds their passwords, keys and cookies in clear text: do not share it.
- **Import a list** first shows what a file holds: the new indexers, those already configured and those that this version does not support. Those already configured are replaced by those of the file, or stay as they are. Nothing changes before you confirm, and an indexer that is not in the file is never removed. A summary then gives the number of indexers added, replaced and ignored, with the reason.
- The proxy, the pauses of the failing sites and the open sessions are not in the file: Cinearr signs in to the sites again. A session cookie may be refused by its site from another computer or address; copy a new one in the settings of the indexer.
- A custom definition is not in the file either: place its `.yml` file in the other installation first, otherwise its indexer is ignored.

### Failing sites

A site that fails several times in a row (down, blocked, quota reached) is paused for the automatic searches: 1 minute after the first failure, then 5, 15, 30 minutes, 1, 3, 6, 12 and at most 24 hours. Searches you start yourself still try it, and a success (or **Test**) ends the pause. The *Indexers* page and *Settings › Subtitles* show the paused sources with a **Resume** button.

### Quality

The quality profile lists the allowed qualities from worst to best, a target quality (no upgrade beyond it), preferred and required languages, what a “MULTi” release contains, minimum seeds, maximum size, required and forbidden terms (plain text or `/regex/`), preferred terms with points, refusal of hardcoded subtitles and an anti-fake size check. Ready-made profiles (*HD-1080p*, *Ultra-HD*…) can be applied in one click.

In the languages, `Original` stands for the original language of the film. A release is in the original version when it has no language tag, when it is marked `VO` or `VOSTFR`, or when it is marked in the original language of the film: `ENGLISH` for an American film, `FRENCH` for a French one.

### Release score

Every release found by a search gets a score: the higher, the better ranked. It adds:

| Part | Points |
|---|---|
| Quality | 50 per step in the allowed qualities of the profile: the worst allowed is worth 50, the next one 100, and so on. A quality not allowed: 0. |
| Revision | 40 per PROPER, REPACK or REAL, at most 2. |
| Preferred languages | 20 for the first language of the profile, 5 less for each next one. |
| Preferred terms | The points set in the profile (by default +2 for HDR, HDR10 and HDR10+; the French profile adds MULTi +10 and VFF +5). |
| Freeleech (private tracker) | 1 |
| Seeds | 2 × log10 of the seeds, rounded: 1 to 3 seeds 0, about 10 seeds 2, 100 seeds 4, 1,000 seeds 6. |

A quality step weighs more than a revision, which weighs more than the preferences and the seeds of a usual release.

The list shows the accepted releases first, by decreasing score; at equal score, season packs come first for series, then the indexer with the highest priority and the largest file. Refused releases come after, greyed, with their score and the reasons of the refusal.

Example, *Jackie Brown* (an American film) with the French profile, whose allowed qualities go from HDTV-720p to Bluray-1080p:

| Release | Score |
|---|---|
| `Jackie.Brown.1997.MULTi.1080p.BluRay.x264-QTZ`, 30 seeds | 400 (Bluray-1080p) + 20 (French) + 10 (MULTi) + 2 (seeds) = **432** |
| `Jackie.Brown.1997.1080p.BluRay.x264-GRP`, 900 seeds | 400 + 0 (English, original version) + 6 (seeds) = **406** |
| `Jackie.Brown.1997.MULTi.720p.WEB-DL.x264-GRP`, 50 seeds | 150 (WEB-DL-720p) + 20 + 10 + 4 = **184** |

To change the balance, edit the preferred languages and the preferred terms of the profile (*Settings › Quality*): `Original` as the first preferred language gives its points to the original version and to the MULTi releases, and a negative value pushes a term down.

### Subtitles

You add the providers you want and enter their account or key when they need one. Each has a **Test** button. In the official releases, **OpenSubtitles.com** is already in the list at the first launch (and after a reset), enabled with the key provided with Cinearr: **Edit** it to enter your account or your own key, or remove it if you do not want it.

| Provider | Needs | Languages | Films | Series |
|---|---|---|---|---|
| OpenSubtitles.com | A free account (optional, raises the daily quota); an API key only if you build Cinearr yourself | All | Yes | Yes |
| SubDL | A free API key | Many | Yes | Yes |
| Addic7ed (Gestdown) | Nothing | Many | No | Yes |
| TVsubtitles.net | Nothing | Many | No | Yes |
| BetaSeries | A free API key ([betaseries.com/api](https://www.betaseries.com/api/)) | French, original | No | Yes |
| Subsource | A free API key | Many | Yes | No |
| YIFY Subtitles | Nothing | Many | Yes | No |
| Subsynchro | Nothing | French | Yes | No |
| Other service | The address of any service exposing the OpenSubtitles.com API (and its key) | — | Yes | Yes |
| Your own site | The address of its search page, with `{query}` where the title goes | — | Yes | Yes |

Nothing restricts you to this list:

- **Other service (OpenSubtitles-compatible API)** is searched automatically like the providers above: a self-hosted aggregator, a mirror, a new service using the same API.
- **Your own site** works with any subtitle website: in the subtitle search of a film or an episode, a *Search on …* button opens its search page with the title filled in (`{query}`, `{title}`, `{original}`, `{year}`, `{imdb}`, `{tmdb}`, `{season}`, `{episode}`, `{s00e00}` and `{lang}` are replaced). You download the subtitle there and add it with **Add a subtitle file**.
- **Add a subtitle file** accepts `.srt`, `.ass`, `.ssa`, `.vtt`, `.sub` or a `.zip`: the file is saved next to the video, converted to UTF-8, and the player loads it.

In the results of a subtitle search, your subtitle languages come first, in the order of *Settings › Subtitles*, and the best scores first within each language.

**A film in your own language needs no subtitles**: when the downloaded file is in the original version of the film (a release tagged with that language, a MULTi or a release without a language tag) and that version is in your first subtitle language, no subtitles are searched automatically after the import, in any language; the history of the film says so. With `fr, en`, a French film in its original version gets none, while an English film still gets its French and English subtitles, even from a MULTi release that also holds a French dubbing. The same goes for the episodes of a series. When *Prefer subtitles for the deaf and hard of hearing* is ticked, the subtitles are searched as for any other film. **Search subtitles** on the page of the film still finds them when you want some.

Without an account, OpenSubtitles.com allows 5 downloads a day; with a free account, 20.

### Built-in keys

The official releases include a TMDB key and an OpenSubtitles.com key, so you can start without creating any. The limits of both services apply to each user separately (per address and per account), not to the key: other Cinearr users do not use up your share.

If one of these services stops accepting the key provided with Cinearr (it can be revoked or blocked), Cinearr tells you in a window, in the side bar and in the settings. You can then enter a key of your own, free, which Cinearr uses instead:

- **TMDB**: create an account on [themoviedb.org](https://www.themoviedb.org/signup), then *Settings › API* and request a “Developer” key (personal use); copy the “API Key” or the “API Read Access Token” into *Settings › General › TMDB key*.
- **OpenSubtitles.com**: on [opensubtitles.com](https://www.opensubtitles.com/en/consumers), *avatar › API consumers › New consumer*; copy the API key into *Settings › Subtitles*, in the OpenSubtitles.com provider.

A key you entered is always used before the built-in one. If you build Cinearr yourself, it has no built-in key unless you give one (see `CONTRIBUTING.md`).

### Players

| Player | Systems | Automatic installation |
|---|---|---|
| [Cinearr player](#cinearr-player) | Windows x64 (installed version), macOS 15 or later, Linux | Comes with Cinearr; on Linux, it needs the `mpv` package, 0.37 or later |
| VLC | Windows, macOS, Linux | Windows and macOS: portable version from download.videolan.org, checksum verified |
| MPC-HC | Windows | Portable version from GitHub (clsid2/mpc-hc), checksum verified |
| mpv | Windows, macOS, Linux | No: `winget install shinchiro.mpv`, `brew install --cask mpv` or your package manager |
| Other | — | Any program that takes the path of the video as argument |

Players installed by Cinearr live in its data folder, in portable mode: they change neither the registry nor an existing installation. The path of *Other player* is the one you choose: Cinearr never fills it in with a player it found or installed. It is kept when you select another player, even after saving, so you can come back to it.

### Cinearr player

Cinearr comes with a player of its own: the complete [mpv](https://mpv.io) engine (every format, hardware decoding, HDR), with an interface used with the mouse, based on [uosc](https://github.com/tomasklaen/uosc). The film opens in the window of the player.

- **Windows**: installed by the installer (x64). It does not exist in the portable version nor on Windows ARM.
- **macOS**: inside the application, for Apple silicon and Intel. It needs macOS 15 or later; on an older one, another player is used.
- **Linux**: the archive brings the interface and its configuration; the engine is the mpv of your distribution, 0.37 or later (Ubuntu 24.04, Debian 13…). When it is missing or too old, *Settings › Player* says so and gives the command that installs it. The mpv of Snap does not suit.
- It does not exist in server mode nor in the Docker image.

Moving the pointer shows the controls; they go away with it.

- **At the top**: the title of the film, or the series with the season and the episode, and the buttons of the window.
- **At the bottom**: play and pause, 10 seconds back or forward, sound, **Audio**, **Subtitles** and full screen, above the progress bar with the time elapsed and the duration. The volume bar is on the right.
- **Audio** lists the audio tracks with their language.
- **Subtitles** lists the tracks and *None*, then the settings of the subtitles: **Subtitle synchronization**, **Size** and **Position**. A click outside the menu closes it.
- **Search for other subtitles**, in the *Subtitles* menu, looks for more with the providers of *Settings › Subtitles*, without stopping the film: the language, the release, the provider and the score of each result are shown in the order of the page of the film. A click downloads the subtitle, saves it next to the video as the page of the film does, and shows it. The search is not available while the film is still being downloaded.
- **Subtitle synchronization**: when the subtitles come too early, delay them with **+0.1 s** or **+1 s** (*later*); when they come too late, bring them forward with **−0.1 s** or **−1 s** (*earlier*). The current value is at the top, the effect is immediate and the film goes on, so several clicks are possible; **Reset to zero** cancels the shift.
- The shift is **remembered for each subtitle**, file or track inside the video: it comes back at the next playback and each time this subtitle is chosen, while a subtitle never adjusted starts at zero. It is shown next to the subtitle, in the player and on the page of the film or the episode. The subtitle file itself is not changed. The shift is forgotten when the subtitle or the video is replaced.

The keyboard shortcuts of mpv work (space: pause, arrows: seek, `f`: full screen, `z` and `Z`: subtitle delay, `q`: quit).

The player opens the chosen file and its subtitles, nothing else: an MKV some of whose chapters are in other files plays its own only.

**Choice of the player**: the Cinearr player is used by default, unless you chose another player. On macOS and Linux, this goes for the new installations: an existing one keeps the player it had, and the Cinearr player is one click away. *Settings › Player* changes it at any time. If it does not start, Cinearr offers another installed player. The *Extra player options* are not given to it. Its files are in the `player` folder of the installation folder (inside the application on macOS), with their licences; a personal mpv keeps its configuration, which the Cinearr player neither reads nor changes. Back to a version of Cinearr without this player, playback uses another installed player.

### On a television

*Settings › Player › Send to a television*, off by default, adds a button next to **Play** on the page of a film and on the row of an episode. It lists the televisions and the players of your network that follow DLNA (most connected televisions, Kodi, some set-top boxes), the Chromecasts and the televisions with Google Cast. The one you choose reads the film from Cinearr: there is nothing to install, and the player of the computer is not used.

- **During the film**, a bar at the bottom of the window gives the pause, the position, the volume and **Stop**, on every page of Cinearr. The remote control of the television works too. One film is played at a time.
- **Cinearr must stay open** until the end of the film: closing it stops the playback. The computer does not go to sleep meanwhile.
- **Subtitles**: the list above the televisions starts on the subtitle chosen on the page. A subtitle file goes with the film, converted when it has to be (`.srt`, `.vtt`, `.ass`, `.ssa`), with the synchronization set in the Cinearr player. Some televisions do not show it. The subtitles inside the video are chosen on the television itself; a Chromecast does not show them.
- **Watched**: the film or the episode is marked by the same rule as in the Cinearr player.
- **Formats**: the file is sent as it is, never converted. When the television does not play it, Cinearr gives the reason or the most likely one, such as DTS audio. Some televisions show the image without the sound, and say so on their screen. A Chromecast never plays DTS or TrueHD audio, nor MPEG-2, MPEG-4 (DivX, Xvid) or VC-1 video: Cinearr says so at once. HEVC, AV1 and Dolby audio depend on its model and on the television.
- Only the films and episodes of the library are sent, not those being downloaded nor the disc images.
- **Permissions**: Windows may ask, the first time, whether Cinearr can use the network: accept it for the private networks, as the television reads the film on this computer. Some televisions also ask on their screen before the first film.
- The computer and the television are on the same local network. A VPN that cuts the local network off prevents it.

While the option is off, Cinearr sends nothing on the network for it and opens no port.

### Data folder

The folder is listed in [Install, update and uninstall](#install-update-and-uninstall). It holds `settings.json`, `library.json`, `series.json`, `history.json`, `blocklist.json`, `lists.json` (state of the import lists), the state of the integrated client (`torrents`), the records of the cross-seed once it runs, the account of the server mode (`auth.json`), the cache of the indexer definitions, the installed players, the log and the copies made before a beta or a return to an older version (`backups`). **Portable mode**: create a folder named `data` next to the executable and everything is stored there.

The settings, the library, the history, the account, the state of the integrated client and the records of the cross-seed keep their previous version beside them (`settings.json.bak`…). When a file is damaged, after a power cut for instance, Cinearr starts with that version and says so in *Activity › History*; the damaged file is kept under the name `<file>.unreadable-<date>`. Without a previous version, the films and the series are rebuilt from the folders, and damaged settings start the setup wizard again.

### Command line

```
cinearr [-data FOLDER] [-browser] [-no-window] [-debug] [-listen ADDRESS:PORT] [-reset-password]
```

| Option | Effect |
|---|---|
| `-data` | Use another data folder |
| `-browser` | Open the interface in the default browser instead of an application window |
| `-no-window` | Run without window; the interface stays reachable in a browser at the address of Cinearr |
| `-debug` | Detailed log from the start |
| `-listen ADDRESS:PORT` | Listen on another address. An address of the network (`0.0.0.0:7979`, `192.168.1.10:7979`) starts the [server mode](#server-mode), with a login |
| `-reset-password` | Server mode: put back the account `admin` / `admin` (a new password is asked at the next login), then exit |

Cinearr runs once for a data folder: started again, it shows the window already open, and several clicks during a slow start open one Cinearr only. With another folder (`-data`) and another port, a second one runs beside it.

Closing the window stops Cinearr (there is no *Quit* button). The downloads continue in your torrent client and are imported at the next launch; those of the integrated client stop with Cinearr and go on at the next launch. An import interrupted by the closing is done again at the next launch.

### Server mode

Cinearr can run on a NAS or a home server and be used from a browser on another device. The server mode starts when Cinearr listens on an address of the network (`-listen 0.0.0.0:7979`) or when the environment variable `CINEARR_SERVER=1` is set (the Docker image sets it). The desktop application is unchanged.

- **Login**: every page asks for a user name and a password. At the first login, use `admin` / `admin`: Cinearr then asks for a new password (8 characters at least, other than `admin`) before anything else. *Stay signed in* keeps the session for 30 days; otherwise it ends with the browser session, and in any case after 24 hours. **Sign out** is in the sidebar.
- **Account**: *Settings › General › Access* changes the user name and the password (the current password is asked; the other sessions end) and creates an **API key** for scripts, sent in the `X-Api-Key` header.
- **Failed logins**: after 5 failures from one address, that address is refused for 15 minutes; failures are written to the log.
- **Forgotten password**: stop Cinearr and run it once with `-reset-password` (with Docker: `docker compose stop cinearr`, `docker compose run --rm cinearr -reset-password`, `docker compose start cinearr`), then sign in with `admin` / `admin`. An account that can no longer be read (damaged file, without a previous version) stays closed: Cinearr does not start until this is done.
- **No player on the server**: the films and episodes show **Download the file** instead of **Play** (the download can resume, and a player can open the link directly). They can also be sent [to a television](#on-a-television) of the network of the server, the only option of the *Player* tab. The installation of players and the folder dialogs are hidden: type the paths of the folders as the server sees them.
- **Updates**: with Docker, the update notice gives the command to run: `docker compose pull && docker compose up -d`.
- **HTTPS**: put Cinearr behind a reverse proxy (Caddy, Nginx, Traefik) to reach it from outside your network. The session cookie is marked *Secure* when the proxy sends `X-Forwarded-Proto: https`.

### Docker

The image `ghcr.io/garmubu/cinearr` (linux/amd64 and linux/arm64) runs Cinearr in [server mode](#server-mode). Its tags follow the releases: `0.8.0`, `0.8` (the latest 0.8.x) and `latest`.

With Docker Compose, take [`deploy/docker/compose.yaml`](../deploy/docker/compose.yaml) and [`deploy/docker/.env.example`](../deploy/docker/.env.example):

```sh
cp .env.example .env    # PUID and PGID (the output of "id"), TZ, DATA_DIR
mkdir -p config data/torrents data/media/movies data/media/tv
docker compose up -d                          # Cinearr alone
docker compose --profile qbittorrent up -d    # with qBittorrent
```

Then open `http://SERVER:7979` and sign in with `admin` / `admin`; a new password is asked at once.

| Path in the container | Content |
|---|---|
| `/config` | Data folder of Cinearr: settings, library, log, account (`auth.json`) |
| `/data` | Torrents and library, in **one** folder so that imports use hard links: `/data/torrents` for the downloads, `/data/media/movies` and `/data/media/tv` for the films and series folders |

| Port | Use |
|---|---|
| `7979` | Interface |
| `51420` TCP and UDP | Incoming connections of the integrated torrent client |

- **Folders**: create them before the first start, owned by `PUID`:`PGID`; a folder created by Docker belongs to root and Cinearr cannot write to it. In the wizard, type the paths as the container sees them (`/data/media/movies`, `/data/torrents`).
- **Torrent client**: the integrated client works as is. With the qBittorrent of the compose file, use the address `http://qbittorrent:8080`, the user name and the temporary password shown by `docker compose logs qbittorrent`, and `/data/torrents` as its download folder. A VPN container (gluetun) is given as an example in comments.
- **Televisions**: to send films [to a television](#on-a-television), the container needs the network of the host. Replace `ports` and `networks` by `network_mode: host`; the address of another container, such as `http://qbittorrent:8080`, then becomes `http://localhost:8080`.
- **No credentials** go into the compose file or the environment: the account is created at the first login.
- **Update**: `docker compose pull && docker compose up -d`. The update notice of Cinearr gives this command. For the beta versions, set `CINEARR_TAG=beta` in the `.env` file (see [Beta versions](#beta-versions)).
- **Health**: the image checks `GET /api/health` (`cinearr -healthcheck`); `docker ps` shows *healthy*.
- **Build the image yourself**: `docker build --build-arg VERSION=0.8.0 -t cinearr .` at the root of the repository.

## Safety

Torrent sites are a common way to spread malware (fake films as `.exe`, `.lnk` shortcuts, password-protected archives). Cinearr applies several barriers:

- **Before the download**: the `.torrent` file list is decoded and inspected. A file that can run (see below), a misleading double extension (`film.mkv.exe`), the absence of video or a tiny main video refuse the release and blocklist it.
- **Magnet links**: the same check runs as soon as the client receives the metadata; a dangerous torrent is deleted with its files.
- **At import**: the downloaded files are inspected a second time, and the start of each video is read: a file that is not a video refuses the release like a dangerous one. A file that cannot be read (disk unplugged, permissions) refuses nothing: the import is tried again later.
- **RAR archives** are read through before anything is written. A password, a program or another archive inside, or no real video refuse the release like a dangerous one. Only the video and its subtitles are extracted, under the names Cinearr gives them; what is extracted is limited to the size announced, for which there must be room on the disk, then the video is checked again.
- **Before playback**, whatever the player, in the library as during the download: a file that is not a video is not opened. It is not deleted.
- **Cinearr player**: it opens the chosen film and its subtitles only, never another file or an internet address that the video would name.
- **Televisions** (off by default): the television reads the film from a small server that is separate from the interface. It is only open during the playback, gives this film and its subtitle only, at an address that cannot be guessed, and answers this television only.
- **Your own rules**: *Settings › Library › Import checks* adds file extensions to refuse in the downloads of films and series (for instance `.url`, `.iso`, `.wmv`), and sets the free space to keep on the library disk (100 MB by default, checked when choosing a release and before every copy).
- **Subtitles**: every subtitle is checked before it is saved: a web page (captcha, login), an empty file or a file without any timed line is refused, and the extension follows the real format. The language code given by a provider is checked too, so a subtitle is always written in the folder of its video.
- **Player installation**: VLC and MPC-HC are installed only when their published SHA-256 checksum matches; without a published checksum, the installation stops.
- **Integrated client**: what the other clients send is checked before it is used. A peer whose messages make no sense is dropped, and the download goes on with the others.
- **Links from the sites**: only `http` and `https` links of indexers and providers are shown.
- **Anti-fake**: a “1080p” release of 300 MB for a two-hour film is refused; suspicious names (executable, codec pack, keygen, password) too.
- **Local application**: the interface only listens on `127.0.0.1` (on the network, the [server mode](#server-mode) asks for a login), checks the host, requires a custom header against cross-site requests and applies a strict content security policy.

What becomes of each file of a download, before it as at import, and with every torrent client:

| In the download | Decision |
|---|---|
| Videos: `.mkv`, `.webm`, `.mp4`, `.mov`, `.avi`, `.ts`, `.m2ts`, `.mpg`, `.vob`, `.wmv`, `.flv`, `.ogv`, `.rm`… | imported |
| Subtitles: `.srt`, `.ass`, `.ssa`, `.vtt`, `.sub` | imported, once their content is checked |
| Programs, installers, scripts, shortcuts of Windows, documents with macros: `.exe`, `.msi`, `.bat`, `.ps1`, `.js`, `.lnk`, `.dmg`, `.apk`, `.docm`… | the release is refused |
| The extensions you refuse in *Settings › Library › Import checks* | the release is refused |
| RAR archives: `.rar`, `.r00`, `.part01.rar`… | ignored beside a video; without one, read at import and extracted, by the rules of this table |
| Other archives: `.zip`, `.7z`… | ignored beside a video; the release is refused without one |
| Everything else: links to a site (`.url`), web pages, images, texts, playlists, disc images (`.iso`, `.img`), unknown types | ignored |

A file that is ignored is never imported, opened nor taken for the film: a release with only a disc image or a playlist is refused. It stays in the download folder, so that the sharing goes on. These rules only apply to the downloads: the files already in your library stay as they are.

Cinearr never runs a downloaded file; only the video is opened, in your player.

## Troubleshooting

- Every failed action shows a notification with its cause, and the sidebar shows the state of the torrent client, the player and the indexers (hover for the exact error).
- **Activity › Log** shows the live log; enable **Detailed log** (*Settings › Data and diagnostics*, or `-debug`) to record every request to the sites, TMDB, the torrent client and the subtitle providers.
- **Export a diagnostic** creates a zip with the log, the crashes, the version, the system, the settings, the library and the history. Every log line is cleaned before it is written, and every file of the zip when it is exported: passwords, keys, tokens, cookies, names of accounts, tracker passkeys, e-mail addresses and the user name in home folder paths (`C:\Users\***\…`, `/home/***/…`) are hidden, so it can be attached to an issue as is. In an address, they are hidden wherever they are written (before the site, in the path or in a parameter), and the site stays readable: `https://***@site.org/rss/***/feed?apikey=***`. Your settings do not change.
- After a crash, the trace is in `crash.log` and the next launch reports it.
- *Cinearr is already running but does not answer*: the Cinearr that has the data folder did not finish its start, or its closing, in a minute. End it (*Task Manager* on Windows, *Activity Monitor* on macOS) and start it again. The file `cinearr.lock` of the data folder is not the cause: it stays there, and only counts while Cinearr runs.

### Current limits

- Series: daily shows (episodes named by date) are not supported. The numbers since the first episode are read for the animes and the soaps only, by the search of an episode; the search of a season and the scan of the library need the season (S01E05).
- No RSS monitoring: films and episodes are searched when you ask (and again after a failed download), not as soon as a new release appears.
- BitTorrent only (no Usenet). Sites protected by Cloudflare challenges (FlareSolverr) and logins with a captcha are not supported; use the “cookie” login when the definition offers it.
- Only the releases in RAR archives are extracted: those in another format (`.zip`, `.7z`…) are refused.
