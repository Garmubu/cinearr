package native

// BroadcasTheNet (BTN), a private tracker for series with a JSON-RPC API
// reached with an API key (150 requests an hour).
//
// Ported from Prowlarr (src/NzbDrone.Core/Indexers/Definitions/
// BroadcastheNet) at commit 51c6aab6474b4c24578b015a620e46743ea5d78b:
// BroadcastheNet.cs, BroadcastheNetRequestGenerator.cs,
// BroadcastheNetParser.cs, BroadcastheNetSettings.cs,
// BroadcastheNetTorrent.cs, BroadcastheNetTorrentQuery.cs and
// BroadcastheNetTorrents.cs, with NzbDrone.Common/Http/JsonRpcRequestBuilder.cs.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"cinearr/internal/i18n"
	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
	"cinearr/internal/rx"
)

var (
	// BroadcastheNetParser.RegexProtocol
	btnProtocol = rx.MustCompile(`^https?:`, 0)
	// BroadcastheNetParser.GetTitle: codecs of full discs
	btnH265 = rx.MustCompile(`\b(H\.?265)\b`, 0)
	btnH264 = rx.MustCompile(`\b(H\.?264)\b`, 0)
)

func init() {
	var cats catMap
	cats.add("SD", catTVSD)
	cats.add("720p", catTVHD)
	cats.add("1080p", catTVHD)
	cats.add("1080i", catTVHD)
	cats.add("2160p", catTVUHD)
	cats.add("Portable Device", catTVSD)

	d := &Definition{
		ID: "broadcasthenet", Name: "BroadcasTheNet",
		Description: "BroadcasTheNet (BTN) is an invite-only torrent tracker focused on TV shows",
		Language:    "en-US", Private: true, Links: []string{"https://api.broadcasthe.net/"}, Upstream: "broadcasthenet",
		Caps:      Caps{TV: true, TVTvdb: true, TVImdb: true},
		RateLimit: 5 * time.Second,
		required:  []string{"apiKey"},
		Settings: []cardigann.SettingsField{
			{Name: "apiKey", Type: "password", Label: "API key"},
		},
	}
	d.search = func(ctx context.Context, ix *Indexer, q cardigann.Query) ([]model.Release, error) {
		return btnSearch(ctx, ix, q, cats)
	}
	register(d)
}

// btnQuery is the filter of getTorrents (BroadcastheNetTorrentQuery).
type btnQuery struct {
	Category string `json:"category,omitempty"`
	Name     string `json:"name,omitempty"`
	Search   string `json:"search,omitempty"`
	Tvdb     string `json:"tvdb,omitempty"`
	Imdb     string `json:"imdb,omitempty"`
}

// btnQueries are the filters of a series search
// (BroadcastheNetRequestGenerator.GetSearchRequests).
func btnQueries(q cardigann.Query) []btnQuery {
	var p btnQuery
	term := q.Keywords
	switch imdb := fullImdb(q.ImdbID); {
	case q.TvdbID > 0:
		p.Tvdb = strconv.Itoa(q.TvdbID)
	case imdb != "":
		p.Imdb = imdb
	}
	if strings.TrimSpace(term) != "" {
		p.Search = strings.ReplaceAll(term, " ", "%")
	}
	switch {
	case q.Season > 0 && q.Episode <= 0:
		// a season: the season packs, then its episodes
		season, episodes := p, p
		season.Category, season.Name = "Season", fmt.Sprintf("Season %d%%", q.Season)
		episodes.Category, episodes.Name = "Episode", fmt.Sprintf("S%02dE%%", q.Season)
		return []btnQuery{season, episodes}
	case q.Season > 0 && q.Episode > 0:
		if q.Episode < 100 {
			p.Name = fmt.Sprintf("S%02dE%%%02d%%", q.Season, q.Episode)
		} else {
			p.Name = fmt.Sprintf("S%02dE%02d%%", q.Season, q.Episode)
		}
		p.Category = "Episode"
		return []btnQuery{p}
	case strings.TrimSpace(term) != "" && isNumber(term) && (p.Tvdb != "" || p.Imdb != ""):
		// absolute episode numbers: no search by id
		return nil
	}
	return []btnQuery{p}
}

func isNumber(s string) bool {
	_, err := strconv.Atoi(s)
	return err == nil
}

func btnSearch(ctx context.Context, ix *Indexer, q cardigann.Query, cats catMap) ([]model.Release, error) {
	var out []model.Release
	for _, p := range btnQueries(q) {
		rels, err := btnCall(ctx, ix, p, cats)
		if err != nil {
			return nil, err
		}
		out = append(out, rels...)
	}
	return out, nil
}

// btnID is the id of a JSON-RPC call (JsonRpcRequestBuilder.CreateNextId).
func btnID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// btnCall runs getTorrents(key, filter, 100, 0).
func btnCall(ctx context.Context, ix *Indexer, p btnQuery, cats catMap) ([]model.Release, error) {
	var msg bytes.Buffer
	params, err := json.Marshal([]any{ix.setting("apiKey"), p, 100, 0})
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(&msg, `{"jsonrpc":"2.0","method":"getTorrents","params":%s,"id":%q}`, params, btnID())
	resp, body, err := ix.doBody(ctx, http.MethodPost, ix.base(), "application/json", msg.Bytes(),
		http.Header{"Accept": {"application/json-rpc, application/json"}})
	if err != nil {
		return nil, err
	}
	u, _ := url.Parse(ix.base())
	return btnParse(ix, resp, body, u.Scheme+":", cats)
}

// btnTorrent is a torrent of the API (BroadcastheNetTorrent).
type btnTorrent struct {
	GroupID     flexInt    `json:"GroupID"`
	TorrentID   flexInt    `json:"TorrentID"`
	Category    string     `json:"Category"`
	Snatched    flexInt    `json:"Snatched"`
	Seeders     flexInt    `json:"Seeders"`
	Leechers    flexInt    `json:"Leechers"`
	Container   string     `json:"Container"`
	Resolution  string     `json:"Resolution"`
	ReleaseName string     `json:"ReleaseName"`
	Size        flexInt    `json:"Size"`
	Time        flexInt    `json:"Time"`
	ImdbID      flexString `json:"ImdbID"`
	InfoHash    string     `json:"InfoHash"`
	DownloadURL string     `json:"DownloadURL"`
}

// btnParse reads an answer of the API (BroadcastheNetParser.ParseResponse).
func btnParse(ix *Indexer, resp *http.Response, body []byte, protocol string, cats catMap) ([]model.Release, error) {
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return nil, i18n.Errorf("%s: access refused (HTTP %d), check the API key", ix.Name, resp.StatusCode)
	case http.StatusNotFound:
		return nil, i18n.Errorf("%s: not found (HTTP 404), check the address", ix.Name)
	case http.StatusServiceUnavailable:
		return nil, i18n.Errorf("%s: limit of %d API requests an hour reached", ix.Name, 150)
	default:
		return nil, i18n.Errorf("%s: HTTP answer %d", ix.Name, resp.StatusCode)
	}
	text := string(body)
	switch {
	case strings.Contains(resp.Header.Get("Content-Type"), "text/html"):
		return nil, i18n.Errorf("%s: the site answered with an HTML page (blocked or unavailable)", ix.Name)
	case strings.Contains(strings.ToLower(text), "call limit exceeded"):
		return nil, i18n.Errorf("%s: limit of %d API requests an hour reached", ix.Name, 150)
	case text == "Query execution was interrupted":
		return nil, i18n.Errorf("%s: internal error of the API", ix.Name)
	}
	var data struct {
		Result *struct {
			Torrents json.RawMessage `json:"torrents"`
			Results  flexInt         `json:"results"`
		} `json:"result"`
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
	}
	if e := strings.TrimSpace(string(data.Error)); e != "" && e != "null" || data.Result == nil {
		return nil, i18n.Errorf("%s: the API answered with an error: %s", ix.Name, strings.TrimSpace(string(data.Error)))
	}
	if data.Result.Results == 0 {
		return nil, nil
	}
	torrents, err := orderedValues[btnTorrent](data.Result.Torrents)
	if err != nil {
		return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
	}
	var out []model.Release
	for _, t := range torrents {
		title := strings.ReplaceAll(t.ReleaseName, `\`, "")
		if c := strings.ToUpper(t.Container); c == "M2TS" || c == "ISO" {
			title = btnH265.ReplaceAllString(title, "HEVC")
			title = btnH264.ReplaceAllString(title, "AVC")
		}
		r := model.Release{
			GUID:        fmt.Sprintf("BTN-%d", int64(t.TorrentID)),
			InfoURL:     fmt.Sprintf("%s//broadcasthe.net/torrents.php?id=%d&torrentid=%d", protocol, int64(t.GroupID), int64(t.TorrentID)),
			DownloadURL: btnProtocol.ReplaceAllString(t.DownloadURL, protocol),
			Title:       title, Categories: cats.newznab(t.Resolution), InfoHash: t.InfoHash,
			Size: int64(t.Size), Grabs: int(t.Snatched), Seeders: int(t.Seeders),
			Peers:                int(t.Leechers + t.Seeders),
			PublishDate:          time.Unix(int64(t.Time), 0).UTC(),
			DownloadVolumeFactor: 0, UploadVolumeFactor: 1,
			MinimumRatio: 1, MinimumSeedTime: 86400, // 24 hours for an episode
		}
		if strings.ToUpper(t.Category) == "SEASON" {
			r.MinimumSeedTime = 432000 // 120 hours for a season
		}
		if n, err := strconv.Atoi(string(t.ImdbID)); err == nil && n > 0 {
			r.ImdbID = fmt.Sprintf("tt%07d", n)
		}
		if len(r.Categories) == 0 { // TV when the resolution is not mapped
			r.Categories = []int{catTV}
		}
		out = append(out, r)
	}
	return out, nil
}

// orderedValues reads the values of a JSON object in their order (or the
// items of an array).
func orderedValues[T any](raw json.RawMessage) ([]T, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if raw[0] == '[' {
		var list []T
		err := json.Unmarshal(raw, &list)
		return list, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil { // {
		return nil, err
	}
	var out []T
	for dec.More() {
		if _, err := dec.Token(); err != nil { // key
			return nil, err
		}
		var v T
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}
