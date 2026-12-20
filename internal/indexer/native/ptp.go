package native

// PassThePopcorn (PTP), a private tracker for films with a JSON API reached
// with an API user and an API key. Each torrent of a film is a release.
//
// Ported from Prowlarr (src/NzbDrone.Core/Indexers/Definitions/
// PassThePopcorn) at commit 51c6aab6474b4c24578b015a620e46743ea5d78b:
// PassThePopcorn.cs, PassThePopcornRequestGenerator.cs,
// PassThePopcornParser.cs, PassThePopcornApi.cs and
// PassThePopcornSettings.cs.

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
	var cats catMap
	cats.add("1", catMovies) // Feature Film
	cats.add("2", catMovies) // Short Film
	cats.add("3", catMovies) // Miniseries
	cats.add("4", catMovies) // Stand-up Comedy
	cats.add("5", catMovies) // Live Performance
	cats.add("6", catMovies) // Movie Collection

	d := &Definition{
		ID: "passthepopcorn", Name: "PassThePopcorn", Description: "PassThePopcorn (PTP) is a Private site for MOVIES / TV",
		Language: "en-US", Private: true, Links: []string{"https://passthepopcorn.me/"}, Upstream: "passthepopcorn",
		Caps:      Caps{Movie: true, MovieImdb: true},
		RateLimit: 4 * time.Second,
		required:  []string{"apiUser", "apiKey"},
		Settings: []cardigann.SettingsField{
			{Name: "apiUser", Type: "text", Label: "API user"},
			{Name: "apiKey", Type: "password", Label: "API key"},
			{Name: "freeleechOnly", Type: "checkbox", Label: "Freeleech only", Default: "false"},
			{Name: "goldenPopcornOnly", Type: "checkbox", Label: "Golden Popcorn only", Default: "false"},
		},
	}
	d.search = func(ctx context.Context, ix *Indexer, q cardigann.Query) ([]model.Release, error) {
		return ptpSearch(ctx, ix, q, cats)
	}
	// PassThePopcorn.GetDownloadRequest: the downloads carry the API keys
	d.download = func(ctx context.Context, ix *Indexer, link string) (*cardigann.DownloadResult, error) {
		resp, body, err := ix.do(ctx, http.MethodGet, link, nil, ix.ptpHeaders())
		if err != nil {
			return nil, err
		}
		return ix.torrentFrom(resp, body)
	}
	register(d)
}

func (ix *Indexer) ptpHeaders() http.Header {
	return http.Header{"Apiuser": {ix.setting("apiUser")}, "Apikey": {ix.setting("apiKey")}}
}

// ptpURL is the address of a search (PassThePopcornRequestGenerator.GetRequest).
func ptpURL(ix *Indexer, cats catMap, term string, q cardigann.Query) string {
	p := params{{"action", "advanced"}, {"json", "noredirect"}, {"grouping", "0"},
		{"order_by", "time"}, {"order_way", "desc"}, {"searchstr", term}}
	if ix.flag("freeleechOnly") {
		p.add("freetorrent", "1")
	}
	if ix.flag("goldenPopcornOnly") {
		p.add("scene", "2")
	}
	// the categories only for the latest releases (no term, no id)
	if strings.TrimSpace(q.Keywords) == "" && q.ImdbID == "" {
		seen := map[string]bool{}
		for _, c := range cats.trackers(q.Categories) {
			if !seen[c] {
				seen[c] = true
				p.add("filter_cat["+c+"]", "1")
			}
		}
	}
	return strings.TrimRight(strings.TrimSpace(ix.base()), "/") + "/torrents.php?" + p.encode()
}

func ptpSearch(ctx context.Context, ix *Indexer, q cardigann.Query, cats catMap) ([]model.Release, error) {
	if q.TmdbID > 0 && q.ImdbID == "" { // no TMDB search
		return nil, nil
	}
	term := sanitize(q.Keywords)
	if imdb := fullImdb(q.ImdbID); imdb != "" {
		term = imdb
	}
	h := ix.ptpHeaders()
	h.Set("Accept", "application/json")
	resp, body, err := ix.do(ctx, http.MethodGet, ptpURL(ix, cats, term, q), nil, h)
	if err != nil {
		return nil, err
	}
	return ptpParse(ix, resp, body, cats)
}

// ptpMovie is a film of the API with its torrents (PassThePopcornMovie).
type ptpMovie struct {
	GroupID    flexString `json:"GroupId"`
	CategoryID flexString `json:"CategoryId"`
	ImdbID     flexString `json:"ImdbId"`
	Torrents   []struct {
		ID            flexInt    `json:"Id"`
		Size          flexInt    `json:"Size"`
		UploadTime    string     `json:"UploadTime"`
		Snatched      flexInt    `json:"Snatched"`
		Seeders       flexInt    `json:"Seeders"`
		Leechers      flexInt    `json:"Leechers"`
		ReleaseName   string     `json:"ReleaseName"`
		FreeleechType flexString `json:"FreeleechType"`
	} `json:"Torrents"`
}

// ptpParse reads an answer of the API (PassThePopcornParser.ParseResponse).
func ptpParse(ix *Indexer, resp *http.Response, body []byte, cats catMap) ([]model.Release, error) {
	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusForbidden:
		return nil, i18n.Errorf("%s: too many requests, try again later", ix.Name)
	case resp.StatusCode == http.StatusTooManyRequests && strings.Contains(string(body), "We are not a TV indexer"):
		return nil, i18n.Errorf("%s: this site has no series", ix.Name)
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, i18n.Errorf("%s: too many requests, try again later", ix.Name)
	default:
		return nil, i18n.Errorf("%s: HTTP answer %d", ix.Name, resp.StatusCode)
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "application/json") {
		return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
	}
	var data struct {
		TotalResults flexString `json:"TotalResults"`
		Movies       []ptpMovie `json:"Movies"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
	}
	if data.TotalResults == "0" || strings.TrimSpace(string(data.TotalResults)) == "" || data.Movies == nil {
		return nil, nil
	}
	freeOnly := ix.flag("freeleechOnly")
	base := strings.TrimRight(ix.base(), "/")
	var out []model.Release
	for _, m := range data.Movies {
		for _, t := range m.Torrents {
			down, up := 1.0, 1.0
			switch strings.ToUpper(string(t.FreeleechType)) {
			case "FREELEECH":
				down = 0
			case "NEUTRAL LEECH":
				down, up = 0, 0
			case "HALF LEECH":
				down = 0.5
			}
			if freeOnly && down != 0 {
				continue
			}
			id := strconv.FormatInt(int64(t.ID), 10)
			r := model.Release{
				GUID: "PassThePopcorn-" + id, Title: t.ReleaseName,
				InfoURL:     base + "/torrents.php?" + url.Values{"id": {string(m.GroupID)}, "torrentid": {id}}.Encode(),
				DownloadURL: base + "/torrents.php?action=download&id=" + id,
				Categories:  cats.newznab(string(m.CategoryID)),
				Size:        int64(t.Size), Grabs: int(t.Snatched), Seeders: int(t.Seeders),
				Peers:                int(t.Leechers + t.Seeders),
				PublishDate:          parseDate(t.UploadTime),
				DownloadVolumeFactor: down, UploadVolumeFactor: up,
				MinimumRatio: 1, MinimumSeedTime: 345600,
			}
			r.ImdbID = fullImdb(string(m.ImdbID))
			out = append(out, r)
		}
	}
	return out, nil
}
