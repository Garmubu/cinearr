package native

// TorrentDay (TD), a private tracker searched through its JSON page with the
// session cookie of the browser.
//
// Ported from Prowlarr (src/NzbDrone.Core/Indexers/Definitions/TorrentDay.cs)
// at commit 51c6aab6474b4c24578b015a620e46743ea5d78b.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"cinearr/internal/i18n"
	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
)

func init() {
	var td catMap
	td.addDesc("25", catMoviesSD, "Movies/480p")
	td.addDesc("96", catMoviesUHD, "Movie/4K")
	td.addDesc("11", catMoviesBluRay, "Movies/Bluray")
	td.addDesc("5", catMoviesBluRay, "Movies/Bluray-Full")
	td.addDesc("103", catMoviesSD, "Movies/Cam")
	td.addDesc("3", catMoviesDVD, "Movies/DVD-R")
	td.addDesc("21", catMoviesSD, "Movies/MP4")
	td.addDesc("22", catMoviesForeign, "Movies/Non-English")
	td.addDesc("13", catMovies, "Movies/Packs")
	td.addDesc("44", catMoviesSD, "Movies/SD/x264")
	td.addDesc("48", catMovies, "Movies/x265")
	td.addDesc("1", catMoviesSD, "Movies/XviD")
	td.addDesc("24", catTVSD, "TV/480p")
	td.addDesc("104", catTVUHD, "TV/4K")
	td.addDesc("32", catTVHD, "TV/Bluray")
	td.addDesc("31", catTVSD, "TV/DVD-R")
	td.addDesc("33", catTVSD, "TV/DVD-Rip")
	td.addDesc("46", catTVSD, "TV/Mobile")
	td.addDesc("82", catTVForeign, "TV/Non-English")
	td.addDesc("14", catTV, "TV/Packs")
	td.addDesc("26", catTVSD, "TV/SD/x264")
	td.addDesc("7", catTVHD, "TV/x264")
	td.addDesc("34", catTVx265, "TV/x265")
	td.addDesc("2", catTVSD, "TV/XviD")
	td.addDesc("10", catConsoleNDS, "Nintendo")
	td.addDesc("4", catPCGames, "PC/Games")
	td.addDesc("18", catConsolePS3, "PS")
	td.addDesc("8", catConsolePSP, "PSP")
	td.addDesc("9", catConsoleXBox, "Xbox")
	td.addDesc("17", catAudioMP3, "Music/Audio")
	td.addDesc("27", catAudio, "Music/Flac")
	td.addDesc("23", catAudioForeign, "Music/Non-English")
	td.addDesc("41", catAudio, "Music/Packs")
	td.addDesc("16", catAudioVideo, "Music/Video")
	td.addDesc("29", catTVAnime, "Anime")
	td.addDesc("42", catAudioAudiobook, "Audio Books")
	td.addDesc("20", catBooks, "Books")
	td.addDesc("102", catBooksForeign, "Books/Non-English")
	td.addDesc("30", catTVDocumentary, "Documentary")
	td.addDesc("95", catTVDocumentary, "Educational")
	td.addDesc("47", catOther, "Fonts")
	td.addDesc("43", catPCMac, "Mac")
	td.addDesc("45", catAudioOther, "Podcast")
	td.addDesc("28", catPC, "Softwa/Packs")
	td.addDesc("12", catPC, "Software")
	td.addDesc("19", catXXX, "XXX/0Day")
	td.addDesc("6", catXXX, "XXX/Movies")
	td.addDesc("15", catXXXPack, "XXX/Packs")
	d := &Definition{
		ID: "torrentday", Name: "TorrentDay", Description: "TorrentDay (TD) is a Private site for TV / MOVIES / GENERAL",
		Language: "en-US", Private: true, Upstream: "torrentday",
		Links: []string{"https://tday.love/", "https://torrentday.cool/", "https://secure.torrentday.com/", "https://classic.torrentday.com/",
			"https://www.torrentday.com/", "https://www.torrentday.me/", "https://torrentday.it/", "https://td.findnemo.net/",
			"https://td.getcrazy.me/", "https://td.venom.global/", "https://td.workisboring.net/", "https://tday.findnemo.net/",
			"https://tday.getcrazy.me/", "https://tday.venom.global/", "https://tday.workisboring.net/"},
		Caps:     Caps{Movie: true, TV: true, MovieImdb: true, TVImdb: true},
		required: []string{"cookie"},
		Settings: append(cookieSettings(),
			cardigann.SettingsField{Name: "freeleechOnly", Type: "checkbox", Label: "Freeleech only", Default: "false"}),
	}
	d.search = func(ctx context.Context, ix *Indexer, q cardigann.Query) ([]model.Release, error) {
		return tdSearch(ctx, ix, q, td)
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

// tdURL is the address of a search (TorrentDayRequestGenerator.GetPagedRequests).
func tdURL(ix *Indexer, cats catMap, q cardigann.Query) string {
	c := cats.trackers(q.Categories)
	if len(c) == 0 {
		c = cats.all()
	}
	link := ix.base() + "t.json?" + strings.Join(c, ";")
	if ix.flag("freeleechOnly") {
		link += ";free"
	}
	link += ";q="
	if imdb := fullImdb(q.ImdbID); imdb != "" {
		link += imdb + url.QueryEscape(" ")
	}
	term := q.Keywords // films: the term as it is
	if q.TV {
		term = tvTerm(q)
	}
	return link + url.QueryEscape(term)
}

func tdSearch(ctx context.Context, ix *Indexer, q cardigann.Query, cats catMap) ([]model.Release, error) {
	// HttpIndexerBase.Fetch: a search by an id the site does not know is skipped
	if q.TvdbID > 0 || q.TmdbID > 0 {
		return nil, nil
	}
	h := ix.cookieHeaders()
	h.Set("Accept", "application/rss+xml, text/rss+xml, application/xml, text/xml")
	resp, body, err := ix.do(withoutRedirects(ctx), http.MethodGet, tdURL(ix, cats, q), nil, h)
	if err != nil {
		return nil, err
	}
	if loc := resp.Header.Get("Location"); resp.StatusCode >= 300 && resp.StatusCode < 400 {
		if strings.Contains(strings.ToLower(loc), "/login.php") {
			return nil, i18n.Errorf("%s: redirected to the login page (session expired or invalid credentials)", ix.Name)
		}
		return nil, i18n.Errorf("%s: unexpected redirect to %s", ix.Name, loc)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, i18n.Errorf("%s: HTTP answer %d", ix.Name, resp.StatusCode)
	}
	return tdParse(ix, body, cats)
}

// tdRow is a torrent of the JSON page.
type tdRow struct {
	Name       string     `json:"name"`
	T          flexInt    `json:"t"`
	Seeders    flexInt    `json:"seeders"`
	Leechers   flexInt    `json:"leechers"`
	ImdbID     flexString `json:"imdb-id"`
	Multiplier *float64   `json:"download-multiplier"`
	Ctime      flexInt    `json:"ctime"`
	C          flexString `json:"c"`
	Size       flexInt    `json:"size"`
	Files      flexInt    `json:"files"`
	Completed  flexInt    `json:"completed"`
}

// tdParse reads the JSON page (TorrentDayParser.ParseResponse).
func tdParse(ix *Indexer, body []byte, cats catMap) ([]model.Release, error) {
	var rows []tdRow
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
	}
	var out []model.Release
	for _, row := range rows {
		id := strconv.FormatInt(int64(row.T), 10)
		details := ix.base() + "details.php?id=" + id
		r := model.Release{
			Title: row.Name, GUID: details, InfoURL: details,
			DownloadURL: ix.base() + "download.php/" + id + "/" + id + ".torrent",
			PublishDate: time.Unix(int64(row.Ctime), 0).UTC(), Categories: cats.newznab(string(row.C)),
			Size: int64(row.Size), Files: int(row.Files), Grabs: int(row.Completed),
			Seeders: int(row.Seeders), Peers: int(row.Seeders + row.Leechers), ImdbID: fullImdb(string(row.ImdbID)),
			DownloadVolumeFactor: 1, UploadVolumeFactor: 1, MinimumRatio: 1, MinimumSeedTime: 259200, // 72 hours
		}
		if row.Multiplier != nil {
			r.DownloadVolumeFactor = *row.Multiplier
		}
		out = append(out, r)
	}
	return out, nil
}
