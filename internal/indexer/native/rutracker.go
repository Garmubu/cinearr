package native

// RuTracker, a Russian semi-private tracker: a free account, forums whose
// pages are in windows-1251.
//
// Ported from Prowlarr (src/NzbDrone.Core/Indexers/Definitions/RuTracker.cs)
// at commit 3b8f0d5dffdf150ea70ae07db0c80c9fc3bce792. Only the categories
// of films and series are kept.

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"cinearr/internal/dom"
	"cinearr/internal/i18n"
	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
	"cinearr/internal/rx"
)

const (
	rutrackerEncoding = "windows-1251"
	// rutrackerSignedIn is what every page shows to a signed-in member.
	rutrackerSignedIn = `id="logged-in-username"`
	// rutrackerMaxCategories is the most categories the site takes in one search.
	rutrackerMaxCategories = 200
)

// rutrackerWildcard is what becomes % in a search.
var rutrackerWildcard = rx.MustCompile(`[^a-zA-Zа-яА-ЯёЁ0-9]+`, 0)

func init() {
	cats := rutrackerCategories()
	d := &Definition{
		ID: "rutracker", Name: "RuTracker.org", Description: "RuTracker.org is a RUSSIAN Semi-Private site with a thriving file-sharing community",
		Language: "ru-RU", SemiPrivate: true, Links: []string{"https://rutracker.org/", "https://rutracker.net/"}, Upstream: "rutracker",
		Caps:      Caps{Movie: true, TV: true},
		RateLimit: 2 * time.Second, // the default of HttpIndexerBase
		required:  []string{"username", "password"},
		Settings: []cardigann.SettingsField{
			{Name: "username", Type: "text", Label: "User name"},
			{Name: "password", Type: "password", Label: "Password"},
			{Name: "russianLetters", Type: "checkbox", Label: "Remove the Russian letters from the titles", Default: "false"},
			{Name: "useMagnetLinks", Type: "checkbox", Label: "Use the magnet links instead of the .torrent files", Default: "false"},
			{Name: "addRussianToTitle", Type: "checkbox", Label: "Add RUS to the titles", Default: "false"},
			{Name: "moveFirstTagsToEndOfReleaseTitle", Type: "checkbox", Label: "Move the first tags to the end of the title", Default: "false"},
			{Name: "moveAllTagsToEndOfReleaseTitle", Type: "checkbox", Label: "Move all the tags to the end of the title", Default: "false"},
		},
	}
	d.search = func(ctx context.Context, ix *Indexer, q cardigann.Query) ([]model.Release, error) {
		var out []model.Release
		for _, link := range rutrackerLinks(ix, cats, q) {
			_, page, err := ix.rutrackerGet(ctx, link)
			if err != nil {
				return nil, err
			}
			out = append(out, rutrackerParse(ix, string(page), cats)...)
		}
		return out, nil
	}
	d.download = rutrackerDownload
	register(d)
}

// rutrackerLinks are the addresses of a search
// (RuTrackerRequestGenerator.GetPageableRequests).
func rutrackerLinks(ix *Indexer, cats catMap, q cardigann.Query) []string {
	term := q.Keywords
	if strings.TrimSpace(term) != "" { // else the latest releases
		term = strings.ReplaceAll(rutrackerWildcard.ReplaceAllString(term, "%"), "-", " ")
		if q.TV && q.Season > 0 {
			term += " ТВ | Сезон: " + strconv.Itoa(q.Season) // the site has no search by episode
		}
	}
	var out []string
	for chunk := range slices.Chunk(cats.trackers(q.Categories), rutrackerMaxCategories) {
		p := params{{"nm", term}, {"f", strings.Join(chunk, ",")}}
		out = append(out, ix.base()+"forum/tracker.php?"+p.encode())
	}
	return out
}

// rutrackerAccount is the login of the site (RuTracker.DoLogin and
// CheckIfLoginNeeded).
var rutrackerAccount = account{
	signedIn: func(_ *Indexer, resp *http.Response, body []byte) bool {
		return !strings.Contains(resp.Header.Get("Location"), "login.php") && strings.Contains(string(body), rutrackerSignedIn)
	},
	login: rutrackerLogin,
}

// rutrackerGet reads a page (or a .torrent) as a signed-in member.
func (ix *Indexer) rutrackerGet(ctx context.Context, link string) (*http.Response, []byte, error) {
	resp, body, err := ix.asMember(ctx, rutrackerAccount, func(member *Indexer) (*http.Response, []byte, error) {
		return member.do(withoutRedirects(ctx), http.MethodGet, link, nil, http.Header{"Accept": {"text/html,*/*;q=0.8"}})
	})
	if err == nil && (len(body) == 0 || body[0] != 'd') {
		body = cardigann.DecodeCharset(body, rutrackerEncoding)
	}
	return resp, body, err
}

func rutrackerLogin(ctx context.Context, ix *Indexer) error {
	link := ix.base() + "forum/login.php"
	var form []string
	for _, f := range [][2]string{{"login_username", ix.setting("username")}, {"login_password", ix.Settings["password"]}, {"login", "Login"}, {"redirect", "index.php"}} {
		form = append(form, f[0]+"="+cardigann.EncodeQueryComponent(f[1], rutrackerEncoding))
	}
	resp, body, err := ix.send(ctx, http.MethodPost, link, strings.NewReader(strings.Join(form, "&")), http.Header{
		"Content-Type": {"application/x-www-form-urlencoded"},
		"Referer":      {link},
	})
	if err != nil {
		return err
	}
	if page := string(cardigann.DecodeCharset(body, rutrackerEncoding)); !strings.Contains(page, rutrackerSignedIn) {
		return ix.loginRefused(resp, find(dom.Parse(page), "h4.warnColor1.tCenter.mrg_16, div.msg-main"))
	}
	return nil
}

// rutrackerDownload fetches a .torrent, or the magnet link of the page of a
// torrent (RuTracker.Download).
func rutrackerDownload(ctx context.Context, ix *Indexer, link string) (*cardigann.DownloadResult, error) {
	resp, body, err := ix.rutrackerGet(ctx, link)
	if err != nil {
		return nil, err
	}
	if strings.Contains(link, "viewtopic.php?t=") {
		if a, _ := dom.QuerySelector(dom.Parse(string(body)), `table.attach a.magnet-link[href^="magnet:?"]`); a != nil {
			href, _ := dom.Attr(a, "href")
			return &cardigann.DownloadResult{Magnet: href}, nil
		}
		return nil, i18n.Errorf("%s: no download link found on the page", ix.Name)
	}
	return ix.torrentFrom(resp, body)
}

// rutrackerParse reads a page of results (RuTrackerParser.ParseResponse).
func rutrackerParse(ix *Indexer, page string, cats catMap) []model.Release {
	o := ruTitleOptions{stripCyrillic: ix.flag("russianLetters"), addRus: ix.flag("addRussianToTitle"),
		moveFirstTagsToEnd: ix.flag("moveFirstTagsToEndOfReleaseTitle"), moveTagsToEnd: ix.flag("moveAllTagsToEndOfReleaseTitle")}
	rows, _ := dom.QuerySelectorAll(dom.Parse(page), "table#tor-tbl > tbody > tr")
	var out []model.Release
	for _, row := range rows {
		text := func(selector string) string { return find(row, selector) }
		attr := func(selector, name string) string { return findAttr(row, selector, name) }
		torrent, details := attr("td.tor-size > a.tr-dl", "href"), attr("td.t-title-col > div.t-title > a.tLink", "href")
		if torrent == "" || details == "" { // the torrent waits for a moderator
			continue
		}
		info := ix.base() + "forum/" + details
		r := model.Release{
			GUID: info, InfoURL: info, DownloadURL: ix.base() + "forum/" + torrent,
			Size: cardigann.GetBytes(attr("td.tor-size", "data-ts_text")), Grabs: cardigann.CoerceInt(text("td:nth-child(9)")),
			DownloadVolumeFactor: 1, UploadVolumeFactor: 1, MinimumRatio: 1,
		}
		if ix.flag("useMagnetLinks") {
			r.DownloadURL = info
		}
		if forum, err := url.Parse(attr("td.f-name-col > div.f-name > a", "href")); err == nil {
			r.Categories = cats.newznab(forum.Query().Get("f"))
		}
		r.Title = ruTitle(text("td.t-title-col > div.t-title > a.tLink"), r.Categories, o)
		if !strings.Contains(text("td:nth-child(7)"), "дн") { // else the days without a seeder
			r.Seeders = cardigann.CoerceInt(text("td:nth-child(7) b"))
		}
		r.Peers = r.Seeders + cardigann.CoerceInt(text("td:nth-child(8)"))
		if at, err := strconv.ParseInt(attr("td:nth-child(10)", "data-ts_text"), 10, 64); err == nil {
			r.PublishDate = time.Unix(at, 0).UTC()
		}
		out = append(out, r)
	}
	slices.SortStableFunc(out, func(a, b model.Release) int { return b.PublishDate.Compare(a.PublishDate) })
	return out
}
