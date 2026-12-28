package native

// UniOtaku, a Brazilian semi-private tracker of animes: a free account.
//
// Ported from Prowlarr (src/NzbDrone.Core/Indexers/Definitions/Uniotaku.cs)
// at commit 0317c7b22fd784744c7663fdbaaa629a0cd316d3.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"cinearr/internal/dom"
	"cinearr/internal/i18n"
	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
	"cinearr/internal/rx"
)

// uniotakuWildcard is what becomes % in a search.
var uniotakuWildcard = rx.MustCompile(`[ -._]+`, 0)

func init() {
	var cats catMap
	cats.addDesc("28", catTVAnime, "Anime")
	cats.addDesc("47", catMoviesOther, "Filme")
	cats.addDesc("48", catTVAnime, "OVA")
	cats.addDesc("49", catBooksComics, "Mangá")
	cats.addDesc("50", catTVOther, "Dorama")
	cats.addDesc("51", catAudio, "OST")
	cats.addDesc("52", catTVAnime, "Anime Completo")
	cats.addDesc("53", catBooksComics, "Mangá Completo")
	cats.addDesc("54", catTVOther, "Dorama Completo")
	cats.addDesc("55", catXXX, "Hentai")
	cats.addDesc("56", catXXXOther, "H Doujinshi")
	cats.addDesc("57", catTVOther, "Tokusatsu")
	cats.addDesc("58", catTVOther, "Live Action")

	d := &Definition{
		ID: "uniotaku", Name: "UniOtaku", Description: "UniOtaku is a BRAZILIAN Semi-Private Torrent Tracker for ANIME",
		Language: "pt-BR", SemiPrivate: true, Links: []string{"https://tracker.uniotaku.com/"}, Upstream: "uniotaku",
		Caps:      Caps{Movie: true, TV: true},
		RateLimit: 2 * time.Second, // the default of HttpIndexerBase
		required:  []string{"username", "password"},
		Settings: []cardigann.SettingsField{
			{Name: "username", Type: "text", Label: "User name"},
			{Name: "password", Type: "password", Label: "Password"},
			{Name: "freeleechOnly", Type: "checkbox", Label: "Freeleech only", Default: "false"},
		},
	}
	d.search = func(ctx context.Context, ix *Indexer, q cardigann.Query) ([]model.Release, error) {
		_, body, err := ix.uniotakuGet(ctx, uniotakuLink(ix, cats, q))
		if err != nil {
			return nil, err
		}
		return uniotakuParse(ix, body, cats, time.Now())
	}
	d.download = uniotakuDownload
	register(d)
}

// uniotakuAccount is the login of the site (Uniotaku.DoLogin and
// CheckIfLoginNeeded): it takes its cookies back once they are no longer
// valid.
var uniotakuAccount = account{
	signedIn: uniotakuSignedIn,
	login: func(ctx context.Context, ix *Indexer) error {
		resp, body, err := ix.send(withoutRedirects(ctx), http.MethodPost, ix.base()+"account-login.php",
			strings.NewReader(params{{"username", ix.setting("username")}, {"password", ix.Settings["password"]}, {"manter", "1"}}.encode()),
			http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "Referer": {ix.base()}})
		if err != nil {
			return err
		}
		if !uniotakuSignedIn(ix, resp, body) {
			return ix.loginRefused(resp, find(dom.Parse(string(body)), ".login-content span.text-red"))
		}
		return nil
	},
}

func uniotakuSignedIn(ix *Indexer, _ *http.Response, _ []byte) bool {
	return ix.cookie("uid") != "" && ix.cookie("pass") != ""
}

func (ix *Indexer) uniotakuGet(ctx context.Context, link string) (*http.Response, []byte, error) {
	return ix.asMember(ctx, uniotakuAccount, func(member *Indexer) (*http.Response, []byte, error) {
		return member.do(ctx, http.MethodGet, link, nil, http.Header{"Accept": {"text/html"}})
	})
}

// uniotakuLink is the address of a search, by the title only
// (UniotakuRequestGenerator.GetPagedRequests).
func uniotakuLink(ix *Indexer, cats catMap, q cardigann.Query) string {
	term := sanitize(q.Keywords)
	if strings.TrimSpace(term) != "" {
		term = "%" + strings.TrimSpace(uniotakuWildcard.ReplaceAllString(term, "%")) + "%"
	}
	category := "0" // all of them: the site takes one or none
	if list := cats.trackers(q.Categories); len(list) == 1 {
		category = list[0]
	}
	status := "0"
	if ix.flag("freeleechOnly") {
		status = "1"
	}
	return ix.base() + "torrents_.php?" + params{{"categoria", category}, {"grupo", "0"}, {"status", status}, {"ordenar", "0"},
		{"start", "0"}, {"length", "100"}, {"search[value]", term}, {"search[regex]", "false"}}.encode()
}

// uniotakuParse reads the table of an answer (UniotakuParser.ParseResponse).
// The site gives no date: Prowlarr puts the rows a minute apart, in their
// order.
func uniotakuParse(ix *Indexer, body []byte, cats catMap, date time.Time) ([]model.Release, error) {
	var data struct {
		Data [][]flexString `json:"data"`
	}
	if json.Unmarshal(body, &data) != nil || data.Data == nil {
		return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
	}
	var out []model.Release
	for _, row := range data.Data {
		date = date.Add(-time.Minute)
		cell := func(i int) string {
			if i < len(row) {
				return string(row[i])
			}
			return ""
		}
		details := dom.Parse(cell(0))
		const link = `a[href^="torrents-details.php?id="]`
		title, page := find(details, link), findAttr(details, link, "href")
		if title == "" || page == "" {
			continue
		}
		if team := find(dom.Parse(cell(7)), `a[href*="teams-view.php?id="]`); team != "" {
			title += " [" + team + "]"
		}
		category := findAttr(dom.Parse(cell(1)), "img[alt]", "alt")
		if category == "" {
			category = "Anime"
		}
		r := model.Release{
			GUID: ix.base() + page, InfoURL: ix.base() + page, DownloadURL: ix.base() + page, Title: title,
			Categories: cats.byDesc(category), Size: cardigann.GetBytes(cell(6)), Grabs: cardigann.CoerceInt(cell(5)),
			Seeders: cardigann.CoerceInt(cell(3)), PublishDate: date, DownloadVolumeFactor: 1, UploadVolumeFactor: 1, MinimumRatio: 0.7,
		}
		if !aboutVideo(r.Categories) { // mangas, music…
			continue
		}
		r.Peers = r.Seeders + cardigann.CoerceInt(cell(4))
		if e, _ := dom.QuerySelector(details, `img[src*="images/free.gif"]`); e != nil {
			r.DownloadVolumeFactor = 0
		} else if e, _ := dom.QuerySelector(details, `img[src*="images/silverdownload.gif"]`); e != nil {
			r.DownloadVolumeFactor = 0.5
		}
		out = append(out, r)
	}
	return out, nil
}

// uniotakuDownload finds the .torrent on the page of a torrent, then
// fetches it (Uniotaku.Download).
func uniotakuDownload(ctx context.Context, ix *Indexer, link string) (*cardigann.DownloadResult, error) {
	_, page, err := ix.uniotakuGet(ctx, link)
	if err != nil {
		return nil, err
	}
	file := findAttr(dom.Parse(string(page)), `a[href^="download.php?id="]`, "href")
	if file == "" {
		return nil, i18n.Errorf("%s: no download link found on the page", ix.Name)
	}
	resp, body, err := ix.uniotakuGet(ctx, ix.base()+file)
	if err != nil {
		return nil, err
	}
	return ix.torrentFrom(resp, body)
}
