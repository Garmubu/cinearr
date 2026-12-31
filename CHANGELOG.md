# Changelog

All notable changes for users are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/) and versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

- **Export and import of the indexers**: the *Indexers* page saves the whole list in a file, with the settings of each site, and reads it on another installation. Before anything changes, a window shows the new indexers and those already configured, which are replaced or kept. The file holds passwords and keys in clear text: do not share it. Its format is documented for other applications.
- **Every genre in Discover**: each genre of TMDB has its row, for the films and for the series (science fiction, drama, romance, crime, war, western, documentary…). A click on the name of a genre opens all its titles, in a list that goes on as you scroll: by popularity, by rating (weighted by the number of votes, so that a title few people rated does not come before the classics) or by release date, month by month.
- **Discover row by row**: each row appears as soon as its titles are known, without waiting for the others. One that is late, or in error, keeps its place: the others do not move.
- **People** in Discover: a third tab searches for an actor, a director, a composer or a writer by name, and shows all their films and series, by job and with the role under each title. They are added to the library from there. Without a search, four rows show the actors, the directors, the composers and the writers of the moment (*Trending*) or the great names (*Popular*). A click on the name of a row opens all the people of the trade, in a list that goes on as you scroll.
- **A click on a portrait**, on the page of a film or of an episode, opens a menu: all the films and series of the person in Discover, or their Wikipedia page, in your browser.
- **Restore from the recycle bin** (*Settings › Recycle bin*): films and episodes go back to their place in the library, with their subtitles. When a title has another version in the library, a window shows both first; they then change places, so that nothing is lost. A title removed from the library comes back to it.
- A release marked `VO` is read as the original version, no longer as a French one, and a release marked in the original language of the film (`ENGLISH` for an American film) counts as the original version too.
- **HDR tags** next to the quality: `HDR`, `HDR10`, `HDR10+`, `HLG` and `Dolby Vision`, in the manual search, in the details of a download, on the page of a film and on the episodes. In the library, they are read in the video itself, whatever its name; the files already there are read once, in the background. The score and the choice of the releases do not change.
- **Notification of the finished downloads** (installed Windows version, integrated client): *Settings › Torrent client › Notify me when a download is finished* shows a Windows notification once a film, an episode or a season is ready to watch, one for each download. A click opens its page. Off by default.
- The points of HDR also go to the releases marked `HDR` alone, `DV.HDR` or `HDR10Plus`, no longer to `HDR10` and `HDR10+` only. The default term is replaced in the existing profiles, with its points; a term you wrote yourself stays as it is.
- **Several clicks open one Cinearr only**: during a slow start, each click opened another Cinearr on the same data. The first one now starts alone, and the others show its window. If it stops or fails meanwhile, the next one takes its place.
- *Settings › Quality*: the help texts of the languages no longer take French as an example.
- Discover: the window of a series no longer has the text about adding it, under its summary.
- *Settings › Player*: choosing *Other player* no longer shows an error before its program is given. A path that leads to nothing is still reported.
- **Releases in RAR archives**, in one or several volumes (`.rar` and `.r00`, `.part01.rar`), films and whole seasons: they are no longer refused. The import extracts the video and its subtitles to the library, and nothing else; *Extracting…* is shown meanwhile, and the torrent goes on seeding. An archive with a password, a program, another archive or no real video refuses the release like a dangerous one; one that is damaged or not whole is an import error. The other formats (`.zip`, `.7z`…) are still refused.
- **Films and episodes on a television** (*Settings › Player › Send to a television*, off by default): a button next to **Play** lists the televisions and players of the network (DLNA) and the Chromecasts, and sends them the film or the episode, without the player of the computer. A bar gives the pause, the position, the volume and the stop. The subtitle chosen goes with the film, which is marked as watched by the same rule as in the Cinearr player. The file is not converted: when the television does not read its format, the reason is given.
- **The films and series folders are watched** while Cinearr runs: a film, an episode or a subtitle added, renamed or deleted by hand is taken into account by itself, once its copy is finished. Only the folder of that film or that series is read. The scan of the launch and **Update the library** remain, for the changes that another computer makes in a network folder in particular.
- A disk that is unplugged no longer empties the library when its folder stays there, empty: the films and episodes keep their files, and what changed meanwhile is read when the disk is back.
- A film or an episode replaced by hand by another file of the same name takes the size and the subtitles of the new one.
- **The videos are checked by their content**: at import, the start of each video is read, and a release whose video is not one is refused like a dangerous one (removed with its files, blocklisted, the reason in the history). Before playback, with any player, a file that is not a video is not opened; it stays where it is.
- **Only the videos and their subtitles are taken from a download**, by the same rules before it and at import. The other files (links to a site, web pages, images, playlists, disc images, unknown types) are ignored and do not refuse the release; programs, scripts and shortcuts still do, with a longer list. A disc image or a playlist is not a film: alone, it refuses the release. Nothing changes for the files already in the library.
- qBittorrent set not to create a folder for each torrent: the import looks at the files of the torrent only, not at those of the others in the same folder.
- Cinearr player: it opens the chosen film and its subtitles only, never another file or an internet address that the video would name. An MKV some of whose chapters are in other files plays its own only.
- Integrated client: two torrents whose files have the same names each keep their own. The second one is saved in a folder of its own inside the download folder; the first one goes on seeding, and the library does not change. Removing one of the two with its files leaves the other.
- Integrated client: everything the other clients send is checked before it is used. A peer whose messages make no sense is dropped, with a line in the log, and the downloads go on with the others.
- Manual search: new results could go on waiting although the pointer was no longer on the list.
- Manual search: a note explains two tags when the pointer is on them, the group that made the release and *freeleech*.
- *Downloads* page: two more columns, *Shared* (the total amount sent for a torrent, whatever the torrent client) and *Indexer* (the site it comes from). Both can be sorted.
- **Export a diagnostic**: the keys, the passwords and the names of accounts written in an address (before the site, in the path or in a parameter) are hidden in every file of the zip, the copy of the settings included. The site stays readable.
- Import: a download that cannot be read (disk unplugged, permissions) is an import error, tried again later: it is neither removed nor blocklisted.
- Import: when the system refuses the access to a folder or to a file, the message names it and says what to do: check the rights, or close the program that uses the file. The error of the system stays in the log. An episode of a season that could not be placed says so too, instead of *Not found in the download*.
- Import: when Cinearr is closed or stopped during an import, the import is done again at the next launch. The film or the episode stayed *Importing* until its download was cancelled; those left so by an earlier version are imported too.
- Import: a new release with the same name as the film or the episode it replaces takes its place only once it is complete in the library. An import that fails (not enough space, protected folder) no longer leaves the library without the old file, with or without the recycle bin.
- **Much less writing on the disk.** The progress of the downloads is shown as before, but the whole library is no longer written every five seconds for it: about 2.7 GB an hour with 2,000 films. The last progress is saved with the next change, and when Cinearr is closed. The first scan of a large library writes about a hundred times less, and changing the films or series folder is immediate, even with thousands of films.
- Docker, and Linux at the end of the session: Cinearr saves its data before it stops, as when its window is closed.
- **Data files that withstand a power cut**: the settings, the library, the history, the account of the server mode, the torrents of the integrated client and the records of the cross-seed each keep their previous version. When one is damaged, Cinearr starts with its previous version, keeps the damaged file beside it and says so in the history. Damaged settings without a previous version start the setup wizard again, and the torrents of the integrated client are never replaced by an empty list.
- Server mode: an account that can no longer be read stays closed until `-reset-password` is used.
- HUNO (hawke-uno) indexer: its releases are found. The rule that cleans their names was not understood.
- RuTor indexer: the size of its releases is read. Diablo Torrent, eStone and World-In-HD: a login refused by the site is reported as such.
- Magnetissimo and Marine Tracker indexers: their definitions are read to the end. They were cut at a quotation mark, which left Magnetissimo without its search.
- The names of the releases are read about twice as fast, and an expression too slow of an indexer definition no longer holds a search: it is left after a second.
- The licences of the works that Cinearr is built with are joined to every download, in `THIRD-PARTY-LICENSES.txt`.

## [0.9.0]

- **Beta update channel**: test versions are chosen in *Settings › Data and diagnostics › Version* (**Switch to the beta version**, **Back to the stable version**); nothing changes for users of the stable version, who are never offered a beta. Betas are numbered after the coming version (`0.9.0_1`, `0.9.0_2`…), offer only newer betas, and show a *beta* tag next to the version. The data files are copied into `backups/` in the data folder before a first beta and before going back to an older version. Docker: tag `beta`.
- **Cinearr player**, installed with Cinearr on Windows (installer, x64): films and episodes play without installing anything else, in a player with the mpv engine and an interface used with the mouse: audio tracks, subtitles, their size and position, and their **synchronization** in steps of 0.1 s or 1 s without stopping the film. It becomes the default player, unless you chose another one in *Settings › Player*; VLC, MPC-HC, a personal mpv and any other player work as before.
- **Optional cross-seed, off by default**: the films and episodes already downloaded are also shared on other trackers you tick (*Settings › Torrent client › Cross-seed*), from the files already there, without downloading anything (integrated client, qBittorrent, Transmission, Deluge). Only the same files are shared, checked piece by piece; a torrent named otherwise seeds from hard links. While the option stays off, nothing changes.
- **Results of the cross-seed** (only when it is on): *Activity › Cross-seed* shows what each search gave, tracker by tracker, and how many films and episodes are concerned; the button **Find where to share** shows its result on the page.
- Cross-seed: a tracker that did not answer was recorded as searched and left alone for 30 days. The search is now made again later, after a pause that grows with the failures. The search of the existing downloads no longer counts the torrents that have left the torrent client.
- Cross-seed: a torrent refused by its tracker was shown as *Seeding* on the page of its film or series. It is now shown as *Tracker error*, with what the tracker answers.
- Cross-seed: with the integrated client, the settings warn that a private tracker may not accept it, as soon as one is ticked.
- Torznab indexers (Prowlarr, Jackett): an error answered by the site, such as a refused key, is shown instead of a search without result.
- ***Downloads* page** in one table, as in a torrent client: size, progress, status, seeds, peers, down and up speeds, time left and ratio each have their column, with filters, a sort by column and the details of each torrent (general, files, trackers). A torrent of the integrated client no longer appears twice, and the peers, the up speed and the ratio are also shown with qBittorrent, Transmission, Deluge and µTorrent.
- Integrated client: **magnet links without a tracker** are accepted, and the public torrents find more peers, with the **DHT** (*Settings › Torrent client*, on by default). It is never used for a private torrent nor for a release of a private indexer, and stops while the downloads go through the proxy (VPN). The listening port is now used in UDP too: open it in your router for both.
- Integrated client: the peers of a public torrent tell each other whom they are connected to (peer exchange), so that a download no longer depends on one tracker.
- Integrated client: **encrypted connections** with the peers, *Preferred* by default (*Required* and *Turned off* in *Settings › Torrent client*). They reach the clients that ask for them and get around some filtering by internet providers; they do not hide the IP address.
- Integrated client: connections over **µTP**, beside TCP (*Settings › Torrent client*, on by default). They reach the peers whose TCP port is closed and give way to the other uses of the internet connection. Like the DHT, they stop while the downloads go through the proxy (VPN).
- Integrated client: the listening port is **opened automatically** on the router (UPnP, NAT-PMP or PCP), so that more peers can reach Cinearr (*Settings › Torrent client*, on by default). The opening is withdrawn when Cinearr closes, and nothing is asked while the downloads go through the proxy (VPN). The top of the *Downloads* page says when the port is open.
- Integrated client: the downloads start sooner, with the few pieces that the peers give at once, and a request refused by a peer is made to another one without waiting (Fast Extension, BEP 6). The pieces of a peer that had none when it connected are now used too.
- Integrated client: a torrent removed with its files while it downloads, such as a release refused by the safety check, no longer leaves a file written at the last moment.
- Cinearr player: the **subtitle synchronization** is remembered for each subtitle, file or track inside the video, instead of applying to all of them. It is shown in the *Subtitles* menu and on the page of the film or the episode, and forgotten when the subtitle or the video is replaced.
- Cinearr player: **Search for other subtitles** in the *Subtitles* menu finds and adds a subtitle during the film, with the providers set in Cinearr. It is saved next to the video.
- **Watched films and episodes**: marked by hand on the pages of the films and series (an episode or a whole season), or automatically by the Cinearr player once 90 % has been played (*Settings › Player*, on by default). The library shows the mark, the number of episodes not watched and a *Not watched* filter. The mark has no effect on the files nor on the downloads.
- **Cinearr player on macOS and Linux**, with the same menus as on Windows. On macOS (15 or later, Apple silicon and Intel), it is part of the application; on Linux, it uses the mpv of the distribution (0.37 or later), with a configuration of its own. It is the default player of the new installations; an existing one keeps its player until you choose this one in *Settings › Player*.
- Cinearr player: with *Resume where I stopped* turned off, leaving with the `Q` key no longer records the position in the folder of the player nor uses it at the next playback.
- **Windows: Cinearr opens in its own window** on every computer, whatever browser is installed. Its size and position are kept.
- **Discover** opens at once: the last rows are kept on the disk, with their posters, and read again in the background after six hours. The first time, the titles are shown without waiting for the posters. The series are loaded behind the films, so the switch to *Series* is immediate.
- Discover: a change of tab right after typing in the search no longer runs that search on the new page.
- TMDB: the requests stay under the limit of the service (40 a second), and those it refuses for this reason are sent again after a pause.
- **Show adult content** (*Settings › General*), off by default: the films and series that TMDB marks as pornographic no longer appear in *Trending*, which did not leave them out, and any other one TMDB still gives is removed from the search and from *Discover*. Ticked, they are shown there with the others.
- **Animes and soaps**: the search of an episode is also made by its number since the first one (`Title 2031` as well as `Title S09E11`), and for the animes with the Japanese title in Latin letters. The file goes to its season as usual. Nothing changes for the other series.
- Animes: `Title S2 - 05` is read as the episode 5 of season 2, instead of a pack of the seasons 2 to 5.
- **Knaben** built-in indexer, ported from Prowlarr: a public search engine over many torrent sites, without an account, for films and series.
- **RuTracker** built-in indexer, ported from Prowlarr, with a free account: user name, password and the options of Prowlarr for the titles and the magnet links.
- **TorrentsCSV** built-in indexer, ported from Prowlarr: a public search engine, without an account.
- **UniOtaku**, **Toloka** and **Anidub** built-in indexers, ported from Prowlarr: a Brazilian, a Ukrainian and a Russian site, with a free account.
- **SubsPlease** and **Anidex** built-in indexers, ported from Prowlarr: two public sites of animes, without an account.
- Indexers: each site of the list *Add an indexer* has a **Test** button, which shows its result on the line. Several sites can be tried in a row without leaving the list, and nothing is added.
- Manual search: the number beside each site is that of its releases in the list, instead of all those it answered. **Show discarded results** adds, at the end, the releases of other titles and those whose name cannot be read, with the reason; for a series, *Download anyway* also works on a name that tells no episode.
- Manual search: the list no longer moves under the pointer when a line appears above it while the sites answer, and the window fits in a narrow screen.
- Indexers: the sites in windows-1251 (Kinozal, NoNaMe Club, PornoLab…) are read with their Russian characters, and searched with them.
- Indexers: some sites gave names, dates or sizes cut short (Torrent9, Nyaa, AnimeTosho…), because the nested groups of their definitions were numbered in the wrong order.

## [0.8.0]

- **Docker image** `ghcr.io/garmubu/cinearr` for linux/amd64 and linux/arm64, in server mode, with a health check (`cinearr -healthcheck`), and a Docker Compose file (`deploy/docker`) with an optional qBittorrent and a gluetun example. `CINEARR_DATA` sets the data folder.
- **Server mode**: listening on the network (`-listen 0.0.0.0:7979`) or `CINEARR_SERVER=1` protects the interface with a login page (`admin` / `admin` at the first login, then a new password is required), sessions with *Stay signed in*, a limit on failed logins, an optional API key for scripts and `-reset-password`. Films and episodes are downloaded from the browser instead of played on the server. The desktop application is unchanged.
- Built-in indexers, ported from Prowlarr: Xthor, the AvistaZ family (AvistaZ, PrivateHD, CinemaZ, ExoticaZ, AnimeZ), BeyondHD, BroadcasTheNet, FileList.io, HDBits, IPTorrents, PassThePopcorn and TorrentDay. These sites have no YAML definition: they now appear in the list of sites with a *Built-in* tag, with their own fields (passkey, API key, session cookie…), and take part in the automatic and manual searches like the other indexers. The PID of the AvistaZ family is hidden in the log and the diagnostic like the other secrets.

## [0.7.3]

- Interface in Portuguese, in two variants: Portugal and Brazil (*Settings › General › Language of the interface*, or the first screen of the setup wizard). The installer, the updater and the uninstaller on Windows are translated too. Choosing Portuguese sets the film pages, the subtitles and the preferred language of releases accordingly.
- Review of the texts in every language: clearer and shorter help texts, consistent terms and capitals, formal address throughout in Spanish, and *tu* throughout in Italian.

## [0.7.2]

- Search: a title with accents is searched without them too (`Amelie 2001` as well as `Amélie 2001`), as Radarr and Sonarr do: release names rarely have accents, and many sites did not find them with an accented title. Films and series.
- Search: release names sent damaged by some sites (The Pirate Bay among them) are repaired: `Am&eacute;lie`, `AmÃ©lie` and `d\'Amélie` now read `Amélie` and `d'Amélie`, in the results and for the ranking.
- Subtitles: a film downloaded in its original version, when that version is in your first subtitle language (a French film for `fr`), gets no automatic subtitles; the history says why. A foreign film keeps its subtitles, even from a MULTi release that also holds a dubbing in your language. The episodes of a series follow the same rule. With *Prefer subtitles for the deaf and hard of hearing* ticked, nothing changes.

## [0.7.1]

- Integrated client: each torrent shows the amount received out of its size while it downloads, and once finished the amount sent, its ratio (even at 0) and how long it has been seeding; the sources and the peers connected are given out of those the trackers announce. A click on a torrent shows its details (dates, folder, indexer, private or public tracker, totals). The list of the films and episodes downloading also gives the number of peers.
- Integrated client: a finished torrent imported into the library says whether its files take space of their own (a copy) or are the files of the library (hard link), and **Delete the sharing files** removes it with its files while the film or the episode stays in the library; the confirmation says how much it frees. The total space that can be freed is shown at the head of the section. No file of the library can be deleted that way.

## [0.7.0]

- **Integrated torrent client (beta)**: a fifth choice in *Settings › Torrent client*, *Integrated (beta)*, lets Cinearr download by itself, without another program. One torrent downloads at a time, the others waiting in a queue; the finished ones keep seeding. It takes `.torrent` files and magnet links that name trackers (no DHT yet), can send its trackers and peers through the SOCKS5 proxy of your VPN, and has a listening port, speed limits and seeding rules. The *Downloads* page shows its torrents with their peers, sources, speeds, ratio and place in the queue, with buttons to pause, resume, download first, stop or resume seeding and remove.
- Version 0.6.6 was not published; its changes come with this version:
- Code cleanup, with no change in use: the search routes left from before the progressive search are removed, the films and series share their title code (TMDB), the API reads every request the same way (an unreadable request now gets a translated message), and the interface shares its test buttons, its settings copy and its date display (the air date of an episode is no longer shown a day early west of Greenwich).

## [0.6.5]

- When a new version is published, a small window at the bottom right offers it when Cinearr starts, without blocking anything: **Yes** opens *Settings › Data and diagnostics* with the updates already checked, so that only **Update now** is left; **No** hides it until the next start. It can be turned off there (*Tell me when a new version is available*).

## [0.6.4]

- Settings: a *Recycle bin* tab lists what the recycle bins of the films and series folders hold (name, folder, size, day, and the total size), and deletes for good the ticked items (*Delete the selection*) or everything (*Empty the recycle bin*), after a confirmation. The number of days the files are kept moves to this tab.
- The torrents sent to qBittorrent (and to Transmission 4 or later) get a label naming the indexer they come from, `indexer:<name>` or `private-indexer:<name>` for a private tracker (`indexeur:` and `indexeur-privé:` in French): the client shows at a glance which torrents must keep seeding.

## [0.6.3]

- Windows: the window of Cinearr has its own button in the taskbar instead of being shown as the browser that draws it (Brave, Chrome, Edge). Pinned to the taskbar, it starts Cinearr rather than the browser.
- Windows: Cinearr started again while it runs (pinned button, Start Menu, desktop shortcut) brings its window forward instead of opening a second one.

## [0.6.2]

- Manual search: the releases show as soon as each indexer answers, without waiting for the slowest one, with the number of indexers still searching under the list. The list does not change while the pointer is on it, so a row does not move under a click; closing the window stops the search.
- Manual search: the releases of the private trackers are shown on demand, with the *Private indexers* switch at the top of the results; they then take their place in the list, ranked with the others. Every indexer is still searched, and the automatic search still uses them all. A release found on a public site and on a private tracker is shown from the public site.
- Indexers: the list goes from the most preferred indexer (priority 1) to the least, and the private trackers carry a *Private* tag. A Torznab feed can be marked as a private tracker.

## [0.6.1]

- Import lists (*Settings › Lists*), as in Radarr and Sonarr: a Letterboxd watchlist or list, Trakt (watchlist, list, popular, trending, anticipated), TMDB (list, collection, person, company, keyword, charts), an RSS feed (Plex watchlist, Letterboxd diary…), a JSON list, StevenLu, another Radarr or Sonarr. A list is read when it is added and then every 24 hours; its new titles are added to the library, a title deleted from the library is not added again, and the films can be searched as soon as they are added. A CSV file exported from Letterboxd or IMDb (or any table of titles) can also be imported once.
- Library: a sort button, left of the filter, orders the films and series alphabetically, by date added, by genre, by decade of release or by country of origin (the last three under headings); choosing the same sort again reverses it, and *No sort* comes back to the usual order. The sort and the filters combine. The countries of origin of the titles already in the library are read once from TMDB.
- Library: the button that updates the library shows its icon only.
- Library update: when the name of the folder of a film gives another year than the film it is linked to (or another TMDB id), the file goes to the film of that title and year. A film found under the wrong title (a folder without a year) is corrected by writing the year in the name of its folder; the wrong film leaves the library when the scan had added it, or goes back to *Wanted* when you had added it.
- Subtitles inside the video (MKV and MP4) are read: the *Subtitles* card of a film and the panel of an episode list them (*in the video*, with their name, such as *Français (forcés)*), the list next to *Play* can start one of them with VLC and mpv, and the automatic subtitle search no longer downloads a language the video already holds.
- The subtitle files that come with a release (named after the video, in a `Subs` folder, or for a season pack those of each episode) are copied next to the video at import, in UTF-8.
- A subtitle file put by hand next to a video is found whatever the way its language is written (`Film.French.srt`, `Film.fre.forced.srt`, `Film.pt-BR.srt`, `Subs/2_English.srt`); without a language in its name, the language is read in its text instead of showing the file as English or not at all.
- A subtitle whose text is clearly in another language than the one the site announced is saved under the language of its text.
- The results of a subtitle search show your subtitle languages first, in the order of the settings: an English subtitle with a higher score no longer comes before a French one when French is your first language.
- macOS: the disk images of a release are added to it a little after the Windows and Linux files, which no longer wait for GitHub to provide a macOS machine.
- A folder chosen with the folder picker of Windows whose name has accents (`Séries`) keeps its accents: the folder was created with an unreadable character instead. A path that still holds an unreadable character is refused with a message asking to choose the folder again, and file names are cleaned of invalid characters and of the names Windows reserves (`CON`, `NUL`…).
- Version 0.6.0 was not published (its release waited for a macOS machine that GitHub did not provide): its changes are those above.

## [0.5.2]

- The update started from the settings (or with `update.exe`) closes every running Cinearr with its window before installing: only the new version is open afterwards. A Cinearr window left open by a Cinearr that stopped is closed at the next launch.
- The windows of the update (its questions, then the progress of the installation), those of the uninstallation and the window of Cinearr started again after an update open in front of the other windows.
- No more text next to the title of the pages: the count of the library, the description of the indexers, the subtitles of *Trending* and *Popular* in Discover, and the error of the torrent client in Downloads (shown in the side bar, and as a notification when a download is sent).
- The test of an indexer says that the site answers, without the number of results.
- Messages, errors and labels start with a capital letter.
- A torrent client, TMDB or GitHub that cannot be reached gives a short message (for a torrent client: check that it is running and that its web interface is enabled); the technical detail is only in the log. The address of a TMDB request, which holds the key, no longer appears in the message.

## [0.5.1]

- Discover: each genre row is its own search on TMDB and always holds ten titles, completed with older or less voted titles of the genre when there are too few recent ones; a title of several genres appears in each of their rows.
- The *Quit* button of the side bar is gone: closing the window stops Cinearr, as before.
- Internal cleanup of the code (unused code removed, code shared by films and series, long files split): no visible change.

## [0.5.0]

- Discover shows rows of ten numbered posters: in *Trending*, the top 10 of the week and then the most popular new titles genre by genre; in *Popular*, the most popular titles of all time genre by genre. A title appears in one genre row only.
- The manual search shows a global score (quality, revision, languages, preferred terms, seeds) in the *Score* column, and the releases are ranked by it; the detail of each score is shown on hover and the calculation is explained in the guide.
- A subtitle downloaded or added appears at once in the list next to *Play*; a subtitle file put by hand next to the video appears when the page of the film or series opens.
- Changing the language of the interface puts it first in the subtitle languages (`en` becomes `fr, en`).
- The welcome screen of the first launch and the first page of the Windows installer carry the motto of Cinearr: *« Pour que la culture soit accessible au plus grand nombre »*.

## [0.4.2]

- mpv: the subtitle chosen in Cinearr is the one shown at the start, and every other subtitle (files and those inside the video) stays available during playback; *No subtitles* starts without any but keeps them all. VLC keeps the other subtitle files of the folder too.
- The player, the folders opened in the Explorer and the updater open in front of the other windows (Windows); on macOS the player is opened like an application, in front.
- Leaving the settings with changes not saved is refused: a red box offers to save or discard them, and shakes at each new attempt.
- Posters are those of the original version of each film or series, whatever the language of the interface; the library gets them at the first launch of this version.

## [0.4.1]

- The windows to choose a folder or a file open in front of Cinearr instead of behind it.
- OpenSubtitles.com is in the subtitle providers from the first launch, with the key provided with Cinearr; edit it to enter your own key or account, or remove it.
- Uninstall no longer talks about installed players: deleting the data removes the data folder of Cinearr only (with the players it downloaded there), never another program, film or download.
- README: a shorter presentation, without the file size.

## [0.4.0]

- Choose the subtitle (or none) active at the launch, next to the **Play** button of a film and in the details of an episode (VLC, mpv and MPC-HC).
- After adding a film or a series, you stay where you were to add other titles; the poster shows that it is in the library.
- The pages of films and series no longer jump back to the top every few seconds, and an opened subtitle list keeps its choice.
- Release languages: MULTi is found whatever surrounds it (`[MULTi]`, `MULTi-GROUP`, `(MULTI)`…), so such releases get their languages and their points; a release without any language tag is taken to be in the original language of the film or series instead of “Unknown”.
- The *Score* column of the manual search is now *Bonus*, with the detail of its points.
- The poster of a series with nothing downloaded no longer shows a badge.
- Uninstall: one window with **Uninstall** and **Cancel** and a box to delete the data too; from *Settings › Apps*, the buttons say **Keep the data** and **Delete the data**.

## [0.3.2]

- The setup wizard no longer asks for a TMDB key: the one provided with Cinearr is used. A key of your own can still be entered in *Settings › General*.
- *Reset Cinearr* also empties the lists of films and series of the library (files on disk are never touched), so films of the old folders no longer stay after a reset.
- At the end of the setup wizard, the films and series folders are read at once; the library no longer shows the report of a previous folder.
- The details of the library report (errors, missing files) no longer close by themselves, and the counts of the *Films* and *Series* tabs follow the library.

## [0.3.1]

- No key to create any more: the official releases include a TMDB key, so the film information works right away (the OpenSubtitles.com key was already included). Your own keys can still be entered and are used first.
- If TMDB or OpenSubtitles.com stops accepting a key provided with Cinearr, a message explains it and leads to the settings to enter your own.
- Changing the settings of a subtitle provider (a new key, an account) lifts its pause after repeated failures.
- Torrent client: switching to another client no longer erases the settings of the previous one; coming back to it brings back its address and account.
- Player: the field of *Other player* is no longer filled in with a player found or installed by Cinearr; the player you chose there is kept when you try another one.

## [0.2.0]

- Windows installer: choice of the folder, Start Menu and desktop shortcuts, `update.exe` to update and `uninstall.exe` to uninstall (with or without the data).
- macOS application (`.dmg`) and Linux install, update and uninstall scripts.
- Cinearr has its own icon.
- *Check for updates* in *Settings › Data and diagnostics*.
- When the language changes, the film and series pages of the library are reloaded in the new language.

## [0.1.0]

First public release.
