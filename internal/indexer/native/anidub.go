package native

// Anidub, the semi-private tracker of a Russian group that dubs animes: a
// free account.
//
// Ported from Prowlarr (src/NzbDrone.Core/Indexers/Definitions/Anidub.cs) at
// commit 0317c7b22fd784744c7663fdbaaa629a0cd316d3. The list of results only
// gives the pages of the animes: each one is read, except those that are
// neither a film nor a series.

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/html"

	"cinearr/internal/dom"
	"cinearr/internal/i18n"
	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
	"cinearr/internal/rx"
)

// anidubEpisode is the season and the episode, or the year, at the end of a
// search: the site finds nothing with them.
var anidubEpisode = rx.MustCompile(`(?:[SsEe]?\d{1,4}){1,2}$`, 0)

// anidubCategories are the sections of the site, by the start of the address
// of their pages (AnidubParser.CategoriesMap and Anidub.SetCapabilities).
var anidubCategories = []struct {
	path    string
	newznab int
}{
	{"/anime_tv/full", catTVAnime},
	{"/anime_tv/anime_ongoing", catTVAnime},
	{"/anime_tv/shonen", catTVAnime},
	{"/anime_tv", catTVAnime},
	{"/xxx", catXXX},
	{"/manga", catBooksComics},
	{"/ost", catAudio},
	{"/podcast", catAudio},
	{"/anime_movie", catMovies},
	{"/anime_ova/anime_ona", catTVAnime},
	{"/anime_ova", catTVAnime},
	{"/dorama/japan_dorama", catTV},
	{"/dorama/korea_dorama", catTV},
	{"/dorama/china_dorama", catTV},
	{"/dorama", catTV},
	{"/anons_ongoing", catOther},
}

func init() {
	d := &Definition{
		ID: "anidub", Name: "Anidub", Description: "Anidub is RUSSIAN anime voiceover group and eponymous anime tracker.",
		Language: "ru-RU", SemiPrivate: true, Links: []string{"https://tr.anidub.com/"}, Upstream: "anidub",
		Caps:      Caps{Movie: true, TV: true},
		RateLimit: 2 * time.Second, // the default of HttpIndexerBase
		required:  []string{"username", "password"},
		Settings: []cardigann.SettingsField{
			{Name: "username", Type: "text", Label: "User name"},
			{Name: "password", Type: "password", Label: "Password"},
		},
	}
	d.search = anidubSearch
	d.download = func(ctx context.Context, ix *Indexer, link string) (*cardigann.DownloadResult, error) {
		resp, body, err := ix.asMember(ctx, anidubAccount, func(member *Indexer) (*http.Response, []byte, error) {
			return member.do(ctx, http.MethodGet, link, nil, nil)
		})
		if err != nil {
			return nil, err
		}
		return ix.torrentFrom(resp, body)
	}
	register(d)
}

// anidubAccount is the login of the site (Anidub.DoLogin and
// CheckIfLoginNeeded).
var anidubAccount = account{
	signedIn: anidubSignedIn,
	login: func(ctx context.Context, ix *Indexer) error {
		// the home page gives a first cookie
		if _, _, err := ix.do(ctx, http.MethodGet, ix.base(), nil, nil); err != nil {
			return err
		}
		resp, body, err := ix.send(ctx, http.MethodPost, ix.base()+"index.php",
			strings.NewReader(params{{"login_name", ix.setting("username")}, {"login_password", ix.Settings["password"]}, {"login", "submit"}}.encode()),
			http.Header{"Content-Type": {"application/x-www-form-urlencoded"}})
		if err != nil {
			return err
		}
		if !anidubSignedIn(ix, resp, body) {
			return ix.loginRefused(resp, find(dom.Parse(string(body)), "#content .berror .berror_c"))
		}
		return nil
	},
}

func anidubSignedIn(_ *Indexer, _ *http.Response, body []byte) bool {
	return strings.Contains(string(body), "index.php?action=logout")
}

// anidubRequest is the search of a title, or the latest pages without one
// (AnidubRequestGenerator.GetPagedRequests).
func anidubRequest(ctx context.Context, ix *Indexer, q cardigann.Query) (*http.Response, []byte, error) {
	term := sanitize(q.Keywords)
	if q.TV {
		term = tvTerm(q)
	}
	accept := http.Header{"Accept": {"text/html"}}
	if strings.TrimSpace(term) == "" {
		return ix.do(ctx, http.MethodGet, ix.base(), nil, accept)
	}
	accept["Content-Type"] = []string{"application/x-www-form-urlencoded"}
	form := params{{"do", "search"}, {"subaction", "search"}, {"search_start", "1"}, {"full_search", "1"}, {"result_from", "1"},
		{"story", strings.TrimRight(anidubEpisode.ReplaceAllString(term, ""), " ")}, {"titleonly", "3"}, {"searchuser", ""},
		{"replyless", "0"}, {"replylimit", "0"}, {"searchdate", "0"}, {"beforeafter", "after"}, {"sortby", ""}, {"resorder", "desc"},
		{"showposts", "1"}, {"catlist[]", "0"}}
	return ix.send(ctx, http.MethodPost, strings.TrimRight(ix.base(), "/")+"/index.php?do=search", strings.NewReader(form.encode()), accept)
}

// anidubSearch reads the results, then the page of each one
// (AnidubParser.ParseResponse).
func anidubSearch(ctx context.Context, ix *Indexer, q cardigann.Query) ([]model.Release, error) {
	_, body, err := ix.asMember(ctx, anidubAccount, func(member *Indexer) (*http.Response, []byte, error) {
		return anidubRequest(ctx, member, q)
	})
	if err != nil {
		return nil, err
	}
	links, _ := dom.QuerySelectorAll(dom.Parse(string(body)), ".searchitem > h3 > a[href], #dle-content > .story > .story_h > .lcol > h2 > a[href]")
	var out []model.Release
	var seen []string
	base, err := url.Parse(ix.base())
	if err != nil {
		return nil, err
	}
	for _, a := range links {
		href, _ := dom.Attr(a, "href")
		page, err := base.Parse(strings.TrimSpace(href))
		if err != nil || page.Scheme != "http" && page.Scheme != "https" || slices.Contains(seen, page.String()) {
			continue
		}
		seen = append(seen, page.String())
		var categories []int
		for _, c := range anidubCategories {
			if strings.HasPrefix(page.Path, c.path) {
				categories = []int{c.newznab}
				break
			}
		}
		if !aboutVideo(categories) {
			continue
		}
		resp, body, err := ix.do(ctx, http.MethodGet, page.String(), nil, http.Header{"Accept": {"text/html"}, "Referer": {ix.base()}})
		switch {
		case err != nil:
			return nil, err
		case resp.StatusCode == http.StatusTooManyRequests:
			return nil, i18n.Errorf("%s: too many requests, try again later", ix.Name)
		case resp.StatusCode >= http.StatusBadRequest:
			return nil, i18n.Errorf("%s: HTTP answer %d", ix.Name, resp.StatusCode)
		}
		out = append(out, anidubParse(ix, page.String(), string(body), categories, time.Now())...)
	}
	return out, nil
}

// anidubParse reads the torrents of a page, one for each quality
// (AnidubParser.ParseRelease).
func anidubParse(ix *Indexer, link, page string, categories []int, now time.Time) []model.Release {
	doc := dom.Parse(page)
	title := find(doc, "#news-title")
	if title == "" {
		return nil
	}
	tabs, _ := dom.QuerySelectorAll(doc, "#tabs .torrent_c > div")
	var out []model.Release
	for _, tab := range tabs {
		id, _ := dom.Attr(tab, "id") // torrent_{id}_info
		number := strings.ReplaceAll(strings.ReplaceAll(id, "torrent_", ""), "_info", "")
		if number == "" {
			continue
		}
		r := model.Release{
			GUID: link + id, InfoURL: link, DownloadURL: ix.base() + "engine/download.php?id=" + url.QueryEscape(number), Title: title,
			Categories: categories, PublishDate: anidubDate(doc, now), Size: cardigann.GetBytes(find(tab, ".list.down > .red")),
			Seeders: cardigann.CoerceInt(find(tab, ".list.down > .li_distribute_m")), Grabs: cardigann.CoerceInt(find(tab, ".list.down > .li_download_m")),
			UploadVolumeFactor: 1,
		}
		r.Peers = r.Seeders + cardigann.CoerceInt(find(tab, ".list.down > .li_swing_m"))
		if quality := anidubQuality(tab.Parent); quality != "" {
			r.Title += " [" + quality + "]"
		}
		out = append(out, r)
	}
	return out
}

// anidubQuality is the quality of the block of a torrent (GetQuality).
func anidubQuality(block *dom.Node) string {
	id, _ := dom.Attr(block, "id")
	switch id = strings.TrimSpace(id); strings.ToLower(id) {
	case "tv720":
		return "HDTV 720p"
	case "tv1080":
		return "HDTV 1080p"
	case "bd720":
		return "BDRip 720p"
	case "bd1080":
		return "BDRip 1080p"
	case "hwp":
		return "SDTV"
	}
	return strings.ToUpper(id)
}

// anidubDate is the date of a page, in the time of Moscow
// (GetDateFromShowPage); the present time when it cannot be read.
func anidubDate(doc *dom.Node, now time.Time) time.Time {
	const layout = "2-01-2006"
	moscow := time.FixedZone("MSK", 3*60*60)
	text := ""
	if e, _ := dom.QuerySelector(doc, ".story_inf > li:nth-child(2)"); e != nil {
		if last := e.LastChild; last != nil && last.Type == html.TextNode {
			text = strings.TrimSpace(last.Data)
		}
	}
	text = strings.NewReplacer("Вчера", now.In(moscow).AddDate(0, 0, -1).Format(layout), "Сегодня", now.In(moscow).Format(layout)).Replace(text)
	if t, err := time.ParseInLocation(layout+", 15:04", text, moscow); err == nil {
		return t.UTC()
	}
	return now.UTC()
}
