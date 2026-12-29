package native

// Anidex, a public site of animes, for the English fansub groups mostly.
//
// Ported from Prowlarr (src/NzbDrone.Core/Indexers/Definitions/Anidex.cs)
// at commit 3b8f0d5dffdf150ea70ae07db0c80c9fc3bce792. Only the categories
// of videos are kept.

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"cinearr/internal/dom"
	"cinearr/internal/i18n"
	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
	"cinearr/internal/torrent"
)

func init() {
	var cats catMap
	cats.addDesc("1", catTVAnime, "Anime - Sub")
	cats.addDesc("2", catTVAnime, "Anime - Raw")
	cats.addDesc("3", catTVAnime, "Anime - Dub")
	cats.addDesc("4", catTVAnime, "LA - Sub")
	cats.addDesc("5", catTVAnime, "LA - Raw")

	d := &Definition{
		ID: "anidex", Name: "Anidex", Description: "Anidex is a Public torrent tracker and indexer, primarily for English fansub groups of anime",
		Language: "en-US", Links: []string{"https://anidex.info/"}, Upstream: "anidex",
		Caps:      Caps{TV: true},
		RateLimit: 2 * time.Second, // the default of HttpIndexerBase
		Settings: []cardigann.SettingsField{
			{Name: "authorisedOnly", Type: "checkbox", Label: "Authorised torrents only", Default: "false"},
			{Name: "languagesOnly", Type: "multi-select", Label: "Languages (none ticked: all)", Options: cardigann.OrderedStrings{ // AnidexLanguage
				{Key: "1", Value: "English"}, {Key: "2", Value: "Japanese"}, {Key: "3", Value: "Polish"}, {Key: "4", Value: "Serbo-Croatian"},
				{Key: "5", Value: "Dutch"}, {Key: "6", Value: "Italian"}, {Key: "7", Value: "Russian"}, {Key: "8", Value: "German"},
				{Key: "9", Value: "Hungarian"}, {Key: "10", Value: "French"}, {Key: "11", Value: "Finnish"}, {Key: "12", Value: "Vietnamese"},
				{Key: "13", Value: "Greek"}, {Key: "14", Value: "Bulgarian"}, {Key: "15", Value: "Spanish (Spain)"}, {Key: "16", Value: "Portuguese (Brazil)"},
				{Key: "17", Value: "Portuguese (Portugal)"}, {Key: "18", Value: "Swedish"}, {Key: "19", Value: "Arabic"}, {Key: "20", Value: "Danish"},
				{Key: "21", Value: "Chinese (Simplified)"}, {Key: "22", Value: "Bengali"}, {Key: "23", Value: "Romanian"}, {Key: "24", Value: "Czech"},
				{Key: "25", Value: "Mongolian"}, {Key: "26", Value: "Turkish"}, {Key: "27", Value: "Indonesian"}, {Key: "28", Value: "Korean"},
				{Key: "29", Value: "Spanish (Latin America)"}, {Key: "30", Value: "Persian"}, {Key: "31", Value: "Malay"}}},
		},
	}
	d.search = func(ctx context.Context, ix *Indexer, q cardigann.Query) ([]model.Release, error) {
		resp, body, err := ix.do(ctx, http.MethodGet, anidexURL(ix, cats, q), nil, http.Header{"Accept": {"text/html"}})
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			return nil, i18n.Errorf("%s: HTTP answer %d", ix.Name, resp.StatusCode)
		}
		return anidexParse(ix, string(body), cats), nil
	}
	register(d)
}

// anidexURL is the address of a search
// (AnidexRequestGenerator.GetPagedRequests).
func anidexURL(ix *Indexer, cats catMap, q cardigann.Query) string {
	p := params{{"page", "search"}, {"s", "upload_timestamp"}, {"o", "desc"}, {"group_id", "0"}, {"q", tvTerm(q)}}
	if ix.flag("authorisedOnly") {
		p.add("a", "1")
	}
	link := ix.base() + "?" + p.encode()
	if ids := cats.trackers(q.Categories); len(ids) > 0 {
		link += "&id=" + strings.Join(ids, ",")
	}
	if languages := ix.setting("languagesOnly"); languages != "" {
		link += "&lang_id=" + languages
	}
	return link
}

// anidexParse reads a page of results (AnidexParser.ParseResponse).
func anidexParse(ix *Indexer, page string, cats catMap) []model.Release {
	rows, _ := dom.QuerySelectorAll(dom.Parse(page), "div#content table > tbody > tr")
	var out []model.Release
	for _, row := range rows {
		text := func(selector string) string {
			if n, _ := dom.QuerySelector(row, selector); n != nil {
				return strings.TrimSpace(dom.Text(n))
			}
			return ""
		}
		attr := func(selector, name string) string {
			if n, _ := dom.QuerySelector(row, selector); n != nil {
				v, _ := dom.Attr(n, name)
				return strings.TrimSpace(v)
			}
			return ""
		}
		link := func(selector string) string {
			if href := attr(selector, "href"); href != "" {
				return ix.base() + strings.TrimLeft(href, "/")
			}
			return ""
		}
		title := attr("td:nth-child(3) span", "title")
		if title == "" {
			continue
		}
		if language := attr("td:nth-child(1) img", "title"); language != "" {
			title += " [" + language + "]"
		}
		r := model.Release{
			Title: title, InfoURL: link("td:nth-child(3) a"), DownloadURL: link(`a[href^="/dl/"]`), MagnetURL: attr(`a[href^="magnet:?"]`, "href"),
			Size: cardigann.GetBytes(text("td:nth-child(7)")), Seeders: cardigann.CoerceInt(text("td:nth-child(9)")),
			Grabs: cardigann.CoerceInt(text("td:nth-child(11)")), UploadVolumeFactor: 1,
		}
		r.GUID, r.Peers = r.InfoURL, r.Seeders+cardigann.CoerceInt(text("td:nth-child(10)"))
		if u, err := url.Parse(attr("td:nth-child(1) a", "href")); err == nil {
			r.Categories = cats.newznab(u.Query().Get("id"))
		}
		if t, err := time.Parse("2006-01-02 15:04:05 UTC", attr("td:nth-child(8)", "title")); err == nil {
			r.PublishDate = t
		}
		if mg, err := torrent.ParseMagnet(r.MagnetURL); err == nil {
			r.InfoHash = mg.InfoHash
		}
		out = append(out, r)
	}
	return out
}
