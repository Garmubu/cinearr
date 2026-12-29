package native

// IPTorrents (IPT), a private tracker searched through its web pages with
// the session cookie and the user agent of the browser.
//
// Ported from Prowlarr (src/NzbDrone.Core/Indexers/Definitions/IPTorrents.cs)
// at commit 51c6aab6474b4c24578b015a620e46743ea5d78b.

import (
	"context"
	"net/http"
	"strings"
	"time"

	"golang.org/x/net/html"

	"cinearr/internal/dom"
	"cinearr/internal/i18n"
	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
	"cinearr/internal/rx"
)

var (
	// IPTorrentsParser.CleanTitle
	iptInvalidChars = rx.MustCompile(`[\u0000-\u0008\u000A-\u001F\u0100-\uFFFF]`, 0)
	iptRequest      = rx.MustCompile(`[\(\[\{]REQ(UEST(ED)?)?[\)\]\}]`, rx.IgnoreCase)
	iptLanguages    = rx.MustCompile(`^\[[a-z0-9 ._-]+\][-._ ](?<title>.*-[a-z0-9]+)$`, rx.IgnoreCase)
)

// cookieSettings are the fields of the sites reached with the session
// cookie of the browser (CookieTorrentBaseSettings).
func cookieSettings() []cardigann.SettingsField {
	return []cardigann.SettingsField{
		{Name: "cookie", Type: "password", Label: "Cookie"},
		{Name: "info", Type: "info", Default: "Copy the Cookie header of a request to the site from the developer tools of the browser, while signed in."},
	}
}

func init() {
	var ipt catMap
	ipt.addDesc("72", catMovies, "Movies")
	ipt.addDesc("87", catMovies3D, "Movie/3D")
	ipt.addDesc("77", catMoviesSD, "Movie/480p")
	ipt.addDesc("101", catMoviesUHD, "Movie/4K")
	ipt.addDesc("89", catMoviesHD, "Movie/BD-R")
	ipt.addDesc("90", catMoviesSD, "Movie/BD-Rip")
	ipt.addDesc("96", catMoviesSD, "Movie/Cam")
	ipt.addDesc("6", catMoviesDVD, "Movie/DVD-R")
	ipt.addDesc("48", catMoviesBluRay, "Movie/HD/Bluray")
	ipt.addDesc("54", catMovies, "Movie/Kids")
	ipt.addDesc("62", catMoviesSD, "Movie/MP4")
	ipt.addDesc("38", catMoviesForeign, "Movie/Non-English")
	ipt.addDesc("68", catMovies, "Movie/Packs")
	ipt.addDesc("20", catMoviesWEBDL, "Movie/Web-DL")
	ipt.addDesc("7", catMoviesSD, "Movie/Xvid")
	ipt.addDesc("100", catMovies, "Movie/x265")
	ipt.addDesc("73", catTV, "TV")
	ipt.addDesc("26", catTVDocumentary, "TV/Documentaries")
	ipt.addDesc("55", catTVSport, "Sports")
	ipt.addDesc("78", catTVSD, "TV/480p")
	ipt.addDesc("23", catTVHD, "TV/BD")
	ipt.addDesc("24", catTVSD, "TV/DVD-R")
	ipt.addDesc("25", catTVSD, "TV/DVD-Rip")
	ipt.addDesc("66", catTVSD, "TV/Mobile")
	ipt.addDesc("82", catTVForeign, "TV/Non-English")
	ipt.addDesc("65", catTV, "TV/Packs")
	ipt.addDesc("83", catTVForeign, "TV/Packs/Non-English")
	ipt.addDesc("79", catTVSD, "TV/SD/x264")
	ipt.addDesc("22", catTVWEBDL, "TV/Web-DL")
	ipt.addDesc("5", catTVHD, "TV/x264")
	ipt.addDesc("99", catTVHD, "TV/x265")
	ipt.addDesc("4", catTVSD, "TV/Xvid")
	ipt.addDesc("74", catConsole, "Games")
	ipt.addDesc("2", catConsoleOther, "Games/Mixed")
	ipt.addDesc("47", catConsoleNDS, "Games/Nintendo DS")
	ipt.addDesc("43", catPCISO, "Games/PC-ISO")
	ipt.addDesc("45", catPCGames, "Games/PC-Rip")
	ipt.addDesc("71", catConsolePS3, "Games/PS3")
	ipt.addDesc("50", catConsoleWii, "Games/Wii")
	ipt.addDesc("44", catConsoleXBox360, "Games/Xbox-360")
	ipt.addDesc("75", catAudio, "Music")
	ipt.addDesc("3", catAudioMP3, "Music/Audio")
	ipt.addDesc("80", catAudioLossless, "Music/Flac")
	ipt.addDesc("93", catAudio, "Music/Packs")
	ipt.addDesc("37", catAudioVideo, "Music/Video")
	ipt.addDesc("21", catAudioVideo, "Podcast")
	ipt.addDesc("76", catOther, "Other/Miscellaneous")
	ipt.addDesc("60", catTVAnime, "Anime")
	ipt.addDesc("1", catPC0day, "Appz")
	ipt.addDesc("86", catPC0day, "Appz/Non-English")
	ipt.addDesc("64", catAudioAudiobook, "AudioBook")
	ipt.addDesc("35", catBooks, "Books")
	ipt.addDesc("102", catBooks, "Books/Non-English")
	ipt.addDesc("94", catBooksComics, "Books/Comics")
	ipt.addDesc("95", catBooksOther, "Books/Educational")
	ipt.addDesc("98", catOther, "Other/Fonts")
	ipt.addDesc("69", catPCMac, "Appz/Mac")
	ipt.addDesc("92", catBooksMags, "Books/Magazines & Newspapers")
	ipt.addDesc("58", catPCMobileOther, "Appz/Mobile")
	ipt.addDesc("36", catOther, "Other/Pics/Wallpapers")
	ipt.addDesc("88", catXXX, "XXX")
	ipt.addDesc("85", catXXXOther, "XXX/Magazines")
	ipt.addDesc("8", catXXX, "XXX/Movie")
	ipt.addDesc("81", catXXX, "XXX/Movie/0Day")
	ipt.addDesc("91", catXXXPack, "XXX/Packs")
	ipt.addDesc("84", catXXXImageSet, "XXX/Pics/Wallpapers")
	settings := append(cookieSettings(),
		cardigann.SettingsField{Name: "userAgent", Type: "text", Label: "User agent of the browser"},
		cardigann.SettingsField{Name: "freeleechOnly", Type: "checkbox", Label: "Freeleech only", Default: "false"},
		cardigann.SettingsField{Name: "searchSortBy", Type: "select", Label: "Order of the results", Default: "0", Options: cardigann.OrderedStrings{
			{Key: "0", Value: "Default"}, {Key: "1", Value: "Seeders"}, {Key: "2", Value: "Leechers"},
			{Key: "3", Value: "Snatches"}, {Key: "4", Value: "Size"}, {Key: "5", Value: "Name"}}},
	)
	d := &Definition{
		ID: "iptorrents", Name: "IPTorrents", Description: "IPTorrents (IPT) is a Private Torrent Tracker for 0DAY / GENERAL.",
		Language: "en-US", Private: true, Upstream: "iptorrents",
		Links: []string{"https://iptorrents.com/", "https://iptorrents.me/", "https://nemo.iptorrents.com/", "https://ipt.getcrazy.me/",
			"https://ipt.findnemo.net/", "https://ipt.beelyrics.net/", "https://ipt.venom.global/", "https://ipt.workisboring.net/",
			"https://ipt.lol/", "https://ipt.cool/", "https://ipt.world/", "https://ipt.octopus.town/"},
		Caps:     Caps{Movie: true, TV: true, MovieImdb: true, TVImdb: true},
		required: []string{"cookie", "userAgent"},
		Settings: settings,
	}
	d.search = func(ctx context.Context, ix *Indexer, q cardigann.Query) ([]model.Release, error) {
		rels, err := iptSearch(ctx, ix, q, ipt)
		return filterByQuery(rels, q), err
	}
	d.download = func(ctx context.Context, ix *Indexer, link string) (*cardigann.DownloadResult, error) {
		resp, body, err := ix.do(ctx, http.MethodGet, link, nil, ix.cookieHeaders())
		if err != nil {
			return nil, err
		}
		return ix.torrentFrom(resp, body)
	}
	register(d)
}

// cookieHeaders are the session cookie and, when set, the user agent of
// the browser.
func (ix *Indexer) cookieHeaders() http.Header {
	h := http.Header{"Cookie": {ix.setting("cookie")}}
	if ua := ix.setting("userAgent"); ua != "" {
		h.Set("User-Agent", ua)
	}
	return h
}

// iptURL is the address of a search (IPTorrentsRequestGenerator.GetPagedRequests).
func iptURL(ix *Indexer, cats catMap, q cardigann.Query) string {
	var p params
	for _, c := range cats.trackers(q.Categories) {
		p.add(c, "")
	}
	if ix.flag("freeleechOnly") {
		p.add("free", "on")
	}
	imdb := fullImdb(q.ImdbID)
	term := q.Keywords // films: the term as it is
	if q.TV {
		term = tvTerm(q)
		if q.Season > 0 && q.Episode <= 0 {
			term += "*"
		}
		term = strings.TrimSpace(term)
	}
	if strings.TrimSpace(q.Keywords) != "" || imdb != "" { // not the latest releases
		if o := map[string]string{"1": "seeders", "2": "leechers", "3": "completed", "4": "size", "5": "name"}[ix.setting("searchSortBy")]; o != "" {
			p.add("o", o)
		}
	}
	if imdb != "" {
		// sphinx: boolean operators and grouping, the id in the description
		p.add("q", "+("+imdb+")")
		p.add("qf", "all")
	}
	if strings.TrimSpace(term) != "" { // the id and the episode in the same query
		p.add("q", "+("+term+")")
	}
	link := ix.base() + "t"
	if len(p) > 0 {
		link += "?" + p.encode()
	}
	return link
}

func iptSearch(ctx context.Context, ix *Indexer, q cardigann.Query, cats catMap) ([]model.Release, error) {
	// HttpIndexerBase.Fetch: a search by an id the site does not know is skipped
	if q.TvdbID > 0 || q.TmdbID > 0 {
		return nil, nil
	}
	h := ix.cookieHeaders()
	h.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	resp, body, err := ix.do(ctx, http.MethodGet, iptURL(ix, cats, q), nil, h)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, i18n.Errorf("%s: HTTP answer %d", ix.Name, resp.StatusCode)
	}
	// IPTorrents.CheckIfLoginNeeded: the page of a signed-in member has the sign-out link
	if !strings.Contains(string(body), "lout.php") {
		return nil, i18n.Errorf("%s: the session cookie is refused; copy it again from the browser", ix.Name)
	}
	return iptParse(ix, string(body), cats)
}

// iptParse reads a page of results (IPTorrentsParser.ParseResponse).
func iptParse(ix *Indexer, page string, cats catMap) ([]model.Release, error) {
	doc := dom.Parse(page)
	var headers []string
	ths, _ := dom.QuerySelectorAll(doc, `table[id="torrents"] > thead > tr > th`)
	for _, th := range ths {
		headers = append(headers, strings.TrimSpace(dom.Text(th)))
	}
	column := func(name string, def int) int {
		for i, h := range headers {
			if h == name {
				return i
			}
		}
		return def
	}
	sizeIndex, filesIndex := column("Sort by size", 5), column("Sort by files", -1)
	rows, _ := dom.QuerySelectorAll(doc, `table[id="torrents"] > tbody > tr`)
	var out []model.Release
	for _, row := range rows {
		titleLink, _ := dom.QuerySelector(row, "a.hv")
		if titleLink == nil { // no results
			continue
		}
		href, _ := dom.Attr(titleLink, "href")
		details := ix.base() + strings.TrimLeft(href, "/")
		dl, _ := dom.QuerySelector(row, `a[href^="/download.php/"]`)
		if dl == nil {
			continue
		}
		dlHref, _ := dom.Attr(dl, "href")
		var publish time.Time
		if sub, _ := dom.QuerySelector(row, "div.sub"); sub != nil {
			parts := strings.Split(dom.Text(sub), "|")
			date, _, _ := strings.Cut(parts[len(parts)-1], " by ")
			publish, _ = cardigann.FromTimeAgo(date)
		}
		icon, _ := dom.QuerySelector(row, `td:nth-of-type(1) a[href^="?"]`)
		if icon == nil {
			return nil, i18n.Errorf("%s: set the option “Torrents - Category column” to “Icons” in the settings of the site, wait a minute and search again", ix.Name)
		}
		catHref, _ := dom.Attr(icon, "href")
		var cells []string
		for c := range row.ChildNodes() {
			if c.Type == html.ElementNode {
				cells = append(cells, dom.Text(c))
			}
		}
		cell := func(i int) string {
			if i >= 0 && i < len(cells) {
				return cells[i]
			}
			return ""
		}
		colIndex := 6
		if len(cells) == 10 {
			colIndex = 7
		}
		grabs := cardigann.CoerceInt(cell(column("Sort by snatches", colIndex)))
		seeders := cardigann.CoerceInt(cell(column("Sort by seeders", colIndex+1)))
		leechers := cardigann.CoerceInt(cell(column("Sort by leechers", colIndex+2)))
		r := model.Release{
			GUID: details, InfoURL: details, DownloadURL: ix.base() + strings.TrimLeft(dlHref, "/"),
			Title: iptCleanTitle(dom.Text(titleLink)), Categories: cats.newznab(strings.TrimPrefix(catHref, "?")),
			Size: cardigann.GetBytes(cell(sizeIndex)), Grabs: grabs, Seeders: seeders, Peers: seeders + leechers,
			PublishDate: publish.UTC(), DownloadVolumeFactor: 1, UploadVolumeFactor: 1,
			MinimumRatio: 1, MinimumSeedTime: 1209600, // 336 hours
		}
		if filesIndex != -1 {
			r.Files = cardigann.CoerceInt(strings.ReplaceAll(cell(filesIndex), "Go to files", ""))
		}
		if free, _ := dom.QuerySelector(row, "span.free"); free != nil {
			r.DownloadVolumeFactor = 0
		}
		out = append(out, r)
	}
	return out, nil
}

// iptCleanTitle drops the characters and the tags that break the parsing
// of the names (IPTorrentsParser.CleanTitle).
func iptCleanTitle(title string) string {
	title = iptInvalidChars.ReplaceAllString(title, "")
	title = iptRequest.ReplaceAllString(title, "")
	title = iptLanguages.ReplaceAllString(title, "${title}")
	return strings.Trim(title, " -:")
}
