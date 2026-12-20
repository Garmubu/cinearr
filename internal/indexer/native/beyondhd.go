package native

// BeyondHD (BHD), a private tracker for HD films and series with a JSON API
// reached with an API key and an RSS key.
//
// Ported from Prowlarr (src/NzbDrone.Core/Indexers/Definitions/BeyondHD.cs)
// at commit 51c6aab6474b4c24578b015a620e46743ea5d78b.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"cinearr/internal/i18n"
	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
)

// beyondhdTypes are the labels of BeyondHDSearchType, by their number.
var beyondhdTypes = []string{"UHD 100", "UHD 66", "UHD 50", "UHD Remux", "BD 50", "BD 25", "BD Remux",
	"2160p", "1080p", "1080i", "720p", "576p", "540p", "DVD 9", "DVD 5", "DVD Remux", "480p", "Other"}

func init() {
	var cats catMap
	cats.addDesc("1", catMovies, "Movies")
	cats.addDesc("2", catTV, "TV")

	types := make(cardigann.OrderedStrings, len(beyondhdTypes))
	for i, t := range beyondhdTypes {
		types[i] = cardigann.KV{Key: strconv.Itoa(i), Value: t}
	}
	d := &Definition{
		ID: "beyondhd", Name: "BeyondHD", Description: "BeyondHD (BHD) is a Private Torrent Tracker for HD MOVIES / TV",
		Language: "en-US", Private: true, Links: []string{"https://beyond-hd.me/"}, Upstream: "beyondhd",
		Caps:     Caps{Movie: true, TV: true, MovieImdb: true, MovieTmdb: true, TVImdb: true},
		required: []string{"apiKey", "rssKey"},
		Settings: []cardigann.SettingsField{
			{Name: "apiKey", Type: "password", Label: "API key"},
			{Name: "rssKey", Type: "password", Label: "RSS key"},
			{Name: "freeleechOnly", Type: "checkbox", Label: "Freeleech only", Default: "false"},
			{Name: "limitedOnly", Type: "checkbox", Label: "Limited UL only", Default: "false"},
			{Name: "refundOnly", Type: "checkbox", Label: "Refund only", Default: "false"},
			{Name: "rewindOnly", Type: "checkbox", Label: "Rewind only", Default: "false"},
			{Name: "searchTypes", Type: "multi-select", Label: "Types of releases", Options: types},
		},
	}
	d.search = func(ctx context.Context, ix *Indexer, q cardigann.Query) ([]model.Release, error) {
		rels, err := beyondhdSearch(ctx, ix, q, cats)
		return filterByQuery(rels, q), err
	}
	register(d)
}

// beyondhdBody is the body of a search (BeyondHDRequestGenerator.GetPagedRequests).
func beyondhdBody(ix *Indexer, cats catMap, q cardigann.Query) []byte {
	var b bytes.Buffer
	n := 0
	field := func(k string, v any) {
		val, _ := json.Marshal(v)
		if n > 0 {
			b.WriteByte(',')
		}
		n++
		key, _ := json.Marshal(k)
		b.Write(key)
		b.WriteByte(':')
		b.Write(val)
	}
	b.WriteByte('{')
	field("action", "search")
	field("rsskey", ix.setting("rssKey"))
	for _, f := range []string{"freeleech", "limited", "refund", "rewind"} {
		if ix.flag(f + "Only") {
			field(f, 1)
		}
	}
	term := sanitize(q.Keywords)
	if q.TV {
		term = tvTerm(q)
	}
	if imdb := fullImdb(q.ImdbID); imdb != "" {
		field("imdb_id", imdb)
	} else if q.TmdbID > 0 && !q.TV {
		field("tmdb_id", "movie/"+strconv.Itoa(q.TmdbID))
	}
	if strings.TrimSpace(term) != "" {
		field("search", strings.TrimSpace(term))
	}
	if c := cats.trackers(q.Categories); len(c) > 0 {
		ids := make([]int, 0, len(c))
		for _, x := range c {
			id, _ := strconv.Atoi(x)
			ids = append(ids, id)
		}
		field("categories", ids)
	}
	var types []string
	for _, i := range ix.ints("searchTypes") {
		if i >= 0 && i < len(beyondhdTypes) && !slices.Contains(types, beyondhdTypes[i]) {
			types = append(types, beyondhdTypes[i])
		}
	}
	if len(types) > 0 {
		field("types", types)
	}
	b.WriteByte('}')
	return b.Bytes()
}

func beyondhdSearch(ctx context.Context, ix *Indexer, q cardigann.Query, cats catMap) ([]model.Release, error) {
	// HttpIndexerBase.Fetch: a search by an id the site does not know is skipped
	if q.TV && (q.TvdbID > 0 || q.TmdbID > 0) {
		return nil, nil
	}
	resp, body, err := ix.doBody(ctx, http.MethodPost, ix.base()+"api/torrents/"+ix.setting("apiKey"), "application/json",
		beyondhdBody(ix, cats, q), http.Header{"Accept": {"application/json"}})
	if err != nil {
		return nil, err
	}
	return beyondhdParse(ix, resp, body, cats)
}

// beyondhdRow is a torrent of the API (BeyondHDTorrent).
type beyondhdRow struct {
	Name      string     `json:"name"`
	InfoHash  string     `json:"info_hash"`
	Category  string     `json:"category"`
	Size      flexInt    `json:"size"`
	Grabs     flexInt    `json:"times_completed"`
	Seeders   flexInt    `json:"seeders"`
	Leechers  flexInt    `json:"leechers"`
	CreatedAt string     `json:"created_at"`
	Download  string     `json:"download_url"`
	URL       string     `json:"url"`
	ImdbID    flexString `json:"imdb_id"`
	TmdbID    flexString `json:"tmdb_id"`
	Freeleech flexBool   `json:"freeleech"`
	Promo25   flexBool   `json:"promo25"`
	Promo50   flexBool   `json:"promo50"`
	Promo75   flexBool   `json:"promo75"`
	Limited   flexBool   `json:"limited"`
}

// beyondhdParse reads an answer of the API (BeyondHDParser.ParseResponse).
func beyondhdParse(ix *Indexer, resp *http.Response, body []byte, cats catMap) ([]model.Release, error) {
	if resp.StatusCode != http.StatusOK {
		return nil, i18n.Errorf("%s: HTTP answer %d", ix.Name, resp.StatusCode)
	}
	ctype := resp.Header.Get("Content-Type")
	switch {
	case strings.Contains(ctype, "text/html") && strings.Contains(strings.ToLower(string(body)), "site maintenance"):
		return nil, i18n.Errorf("%s: the site is under maintenance", ix.Name)
	case strings.Contains(ctype, "text/html"):
		return nil, i18n.Errorf("%s: the site answered with an HTML page (blocked or unavailable)", ix.Name)
	case !strings.Contains(ctype, "application/json"):
		return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
	case strings.Contains(strings.ToLower(string(body)), "invalid api key"):
		return nil, i18n.Errorf("%s: access refused (HTTP %d), check the API key", ix.Name, http.StatusUnauthorized)
	}
	var data struct {
		StatusCode    flexInt       `json:"status_code"`
		StatusMessage string        `json:"status_message"`
		Results       []beyondhdRow `json:"results"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
	}
	if data.StatusCode == 0 {
		return nil, i18n.Errorf("%s: the API answered with an error: %s", ix.Name, data.StatusMessage)
	}
	freeOnly, limitedOnly := ix.flag("freeleechOnly"), ix.flag("limitedOnly")
	var out []model.Release
	for _, row := range data.Results {
		if freeOnly && !bool(row.Freeleech) || limitedOnly && !bool(row.Limited) {
			continue
		}
		r := model.Release{
			Title: row.Name, DownloadURL: row.Download, InfoHash: row.InfoHash, InfoURL: row.URL, GUID: row.URL,
			Categories: cats.byDesc(row.Category), PublishDate: parseDate(row.CreatedAt),
			Size: int64(row.Size), Grabs: int(row.Grabs), Seeders: int(row.Seeders),
			ImdbID: fullImdb(string(row.ImdbID)), Peers: int(row.Leechers + row.Seeders),
			DownloadVolumeFactor: 1, UploadVolumeFactor: 1, MinimumRatio: 1, MinimumSeedTime: 172800,
		}
		switch {
		case bool(row.Freeleech) || bool(row.Limited):
			r.DownloadVolumeFactor = 0
		case bool(row.Promo75):
			r.DownloadVolumeFactor = 0.25
		case bool(row.Promo50):
			r.DownloadVolumeFactor = 0.5
		case bool(row.Promo25):
			r.DownloadVolumeFactor = 0.75
		}
		// BHD can return odd values for TMDB: "movie/123"
		if parts := strings.Split(string(row.TmdbID), "/"); len(parts) > 1 {
			r.TmdbID, _ = strconv.Atoi(strings.TrimSpace(parts[1]))
		}
		out = append(out, r)
	}
	slices.SortStableFunc(out, func(a, b model.Release) int { return b.PublishDate.Compare(a.PublishDate) })
	return out, nil
}
