package native

// TorrentsCSV, a public search engine over a shared list of torrents,
// without an account.
//
// Ported from Prowlarr (src/NzbDrone.Core/Indexers/Definitions/TorrentsCSV.cs)
// at commit 0317c7b22fd784744c7663fdbaaa629a0cd316d3. The site gives neither
// a category nor a link: the releases are read by their name alone, and
// their magnet link is made from the hash.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"cinearr/internal/i18n"
	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
	"cinearr/internal/torrent"
)

func init() {
	d := &Definition{
		ID: "torrentscsv", Name: "TorrentsCSV", Description: "Torrents.csv is a self-hostable open source torrent search engine and database", Language: "en-US",
		Links: []string{"https://torrents-csv.com/"}, Upstream: "torrentscsv",
		Caps:      Caps{Movie: true, TV: true},
		RateLimit: 2 * time.Second, // the default of HttpIndexerBase
		noLatest:  true,
	}
	d.search = func(ctx context.Context, ix *Indexer, q cardigann.Query) ([]model.Release, error) {
		link := torrentscsvLink(ix, q)
		if link == "" {
			return nil, nil
		}
		resp, body, err := ix.do(ctx, http.MethodGet, link, nil, http.Header{"Accept": {"application/json"}})
		if err != nil {
			return nil, err
		}
		return torrentscsvParse(ix, resp, body)
	}
	register(d)
}

// torrentscsvLink is the address of a search, "" when the term is too short
// (TorrentsCSVRequestGenerator.GetPagedRequests).
func torrentscsvLink(ix *Indexer, q cardigann.Query) string {
	term := sanitize(q.Keywords)
	if q.TV {
		term = tvTerm(q)
	}
	if strings.TrimSpace(term) == "" || utf8.RuneCountInString(term) < 3 {
		return ""
	}
	return strings.TrimRight(ix.base(), "/") + "/service/search?" + params{{"size", "100"}, {"q", term}}.encode()
}

// torrentscsvParse reads an answer (TorrentsCSVParser.ParseResponse).
func torrentscsvParse(ix *Indexer, resp *http.Response, body []byte) ([]model.Release, error) {
	if resp.StatusCode != http.StatusOK {
		return nil, i18n.Errorf("%s: HTTP answer %d", ix.Name, resp.StatusCode)
	}
	var data struct {
		Torrents []*struct {
			Hash      string  `json:"infohash"`
			Name      string  `json:"name"`
			Size      int64   `json:"size_bytes"`
			Created   int64   `json:"created_unix"`
			Seeders   flexInt `json:"seeders"`
			Leechers  flexInt `json:"leechers"`
			Completed flexInt `json:"completed"`
		} `json:"torrents"`
	}
	if json.Unmarshal(body, &data) != nil {
		return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
	}
	var out []model.Release
	for _, t := range data.Torrents {
		if t == nil {
			continue
		}
		hash, err := torrent.NormalizeHash(t.Hash)
		if err != nil {
			continue // nothing to download
		}
		out = append(out, model.Release{
			GUID: "magnet:?xt=urn:btih:" + t.Hash, Title: t.Name, InfoHash: hash, MagnetURL: torrent.BuildMagnet(hash, t.Name),
			InfoURL:    strings.TrimRight(ix.base(), "/") + "/search?q=" + url.QueryEscape(t.Name), // there is no page of a torrent
			Categories: []int{catOther}, PublishDate: time.Unix(t.Created, 0).UTC(), Size: t.Size, Grabs: int(t.Completed),
			Seeders: int(t.Seeders), Peers: int(t.Leechers + t.Seeders), UploadVolumeFactor: 1,
		})
	}
	slices.SortStableFunc(out, func(a, b model.Release) int { return b.PublishDate.Compare(a.PublishDate) })
	return out, nil
}
