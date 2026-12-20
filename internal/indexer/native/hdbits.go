package native

// HDBits, a private tracker for HD films and series with a JSON API reached
// with the user name and the passkey.
//
// Ported from Prowlarr (src/NzbDrone.Core/Indexers/Definitions/HDBits) at
// commit 51c6aab6474b4c24578b015a620e46743ea5d78b: HDBits.cs,
// HDBitsRequestGenerator.cs, HDBitsParser.cs, HDBitsApi.cs and
// HDBitsSettings.cs.

import (
	"bytes"
	"context"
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

// HDBitsRequestGenerator: the separators of a film title become spaces
var hdbitsNonWord = rx.MustCompile(`[\W]+`, 0)

func init() {
	var cats catMap
	cats.add("1", catMovies)        // Movie
	cats.add("2", catTV)            // TV
	cats.add("3", catTVDocumentary) // Documentary
	cats.add("4", catAudio)         // Music
	cats.add("5", catTVSport)       // Sport
	cats.add("6", catAudio)         // Audio Track
	cats.add("7", catXXX)           // XXX
	cats.add("8", catOther)         // Misc/Demo

	d := &Definition{
		ID: "hdbits", Name: "HDBits", Description: "Best HD Tracker", Language: "en-US", Private: true,
		Links: []string{"https://hdbits.org/"}, Upstream: "hdbits",
		Caps:     Caps{Movie: true, TV: true, MovieImdb: true, TVTvdb: true},
		required: []string{"username", "passkey"},
		Settings: []cardigann.SettingsField{
			{Name: "username", Type: "text", Label: "Username"},
			{Name: "passkey", Type: "password", Label: "Passkey"},
			{Name: "codecs", Type: "multi-select", Label: "Codecs", Options: cardigann.OrderedStrings{
				{Key: "1", Value: "H.264"}, {Key: "2", Value: "MPEG-2"}, {Key: "3", Value: "VC-1"}, {Key: "4", Value: "XviD"}, {Key: "5", Value: "HEVC"}}},
			{Name: "mediums", Type: "multi-select", Label: "Mediums", Options: cardigann.OrderedStrings{
				{Key: "1", Value: "Blu-ray/HD DVD"}, {Key: "3", Value: "Encode"}, {Key: "4", Value: "Capture"}, {Key: "5", Value: "Remux"}, {Key: "6", Value: "WEB-DL"}}},
			{Name: "origins", Type: "multi-select", Label: "Origins", Options: cardigann.OrderedStrings{
				{Key: "0", Value: "Undefined"}, {Key: "1", Value: "Internal"}}},
			{Name: "freeleechOnly", Type: "checkbox", Label: "Freeleech only", Default: "false"},
			{Name: "useFilenames", Type: "checkbox", Label: "Use the file names of the torrents as titles", Default: "true"},
		},
	}
	d.search = func(ctx context.Context, ix *Indexer, q cardigann.Query) ([]model.Release, error) {
		return hdbitsSearch(ctx, ix, q, cats)
	}
	register(d)
}

// hdbitsQuery is the body of a search (TorrentQuery).
type hdbitsQuery struct {
	Username string      `json:"username"`
	Passkey  string      `json:"passkey"`
	Search   string      `json:"search,omitempty"`
	Category []int       `json:"category,omitempty"`
	Codec    []int       `json:"codec,omitempty"`
	Medium   []int       `json:"medium,omitempty"`
	Origin   []int       `json:"origin,omitempty"`
	Imdb     *hdbitsImdb `json:"imdb,omitempty"`
	Tvdb     *hdbitsTvdb `json:"tvdb,omitempty"`
	Limit    int         `json:"limit,omitempty"`
}

type hdbitsImdb struct {
	ID int `json:"id"`
}

type hdbitsTvdb struct {
	ID      int    `json:"id"`
	Season  int    `json:"season,omitempty"`
	Episode string `json:"episode,omitempty"`
}

// ints reads a multi-select setting ("1,3").
func (ix *Indexer) ints(name string) []int {
	var out []int
	for _, s := range strings.Split(ix.setting(name), ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// imdbNumber is the number of an IMDb id (ParseUtil.GetImdbId), 0 if none.
func imdbNumber(s string) int {
	m := imdbID.FindStringMatch(s)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m.GroupNum(1).Value)
	return n
}

func hdbitsSearch(ctx context.Context, ix *Indexer, q cardigann.Query, cats catMap) ([]model.Release, error) {
	// HttpIndexerBase.Fetch: a search by an id the site does not know is skipped
	if q.TV && q.ImdbID != "" || !q.TV && q.TmdbID > 0 {
		return nil, nil
	}
	body := hdbitsQuery{Username: ix.setting("username"), Passkey: ix.setting("passkey"),
		Codec: ix.ints("codecs"), Medium: ix.ints("mediums"), Origin: ix.ints("origins"), Limit: 100}
	for _, c := range cats.trackers(q.Categories) {
		n, _ := strconv.Atoi(c)
		body.Category = append(body.Category, n)
	}
	imdb := imdbNumber(q.ImdbID)
	if q.TV {
		if q.TvdbID == 0 && imdb == 0 && strings.TrimSpace(q.Keywords) != "" {
			body.Search = tvTerm(q)
		}
		if q.TvdbID != 0 {
			body.Tvdb = &hdbitsTvdb{ID: q.TvdbID, Season: q.Season}
			if q.Episode > 0 {
				body.Tvdb.Episode = strconv.Itoa(q.Episode)
			}
		}
	} else if imdb == 0 && strings.TrimSpace(q.Keywords) != "" {
		body.Search = strings.TrimSpace(hdbitsNonWord.ReplaceAllString(sanitize(q.Keywords), " "))
	}
	if imdb != 0 {
		body.Imdb = &hdbitsImdb{ID: imdb}
	}
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	resp, answer, err := ix.doBody(ctx, http.MethodPost, ix.base()+"api/torrents", "application/json", data,
		http.Header{"Accept": {"application/json"}})
	if err != nil {
		return nil, err
	}
	return hdbitsParse(ix, resp, answer, cats)
}

// hdbitsRow is a torrent of the API (TorrentQueryResponse).
type hdbitsRow struct {
	ID            flexString `json:"id"`
	Hash          string     `json:"hash"`
	Leechers      flexInt    `json:"leechers"`
	Seeders       flexInt    `json:"seeders"`
	Name          string     `json:"name"`
	TimesComplete flexInt    `json:"times_completed"`
	Size          flexInt    `json:"size"`
	Added         string     `json:"added"`
	NumFiles      flexInt    `json:"numfiles"`
	FileName      string     `json:"filename"`
	FreeLeech     string     `json:"freeleech"`
	TypeCategory  flexInt    `json:"type_category"`
	TypeMedium    flexInt    `json:"type_medium"`
	TypeOrigin    flexInt    `json:"type_origin"`
	Imdb          *struct {
		ID flexInt `json:"id"`
	} `json:"imdb"`
}

// hdbitsParse reads an answer of the API (HDBitsParser.ParseResponse).
func hdbitsParse(ix *Indexer, resp *http.Response, body []byte, cats catMap) ([]model.Release, error) {
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden:
		return nil, i18n.Errorf("%s: too many requests, try again later", ix.Name)
	default:
		return nil, i18n.Errorf("%s: HTTP answer %d", ix.Name, resp.StatusCode)
	}
	var data struct {
		Status  *flexInt        `json:"status"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &data); err != nil || data.Status == nil {
		return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
	}
	if *data.Status != 0 {
		return nil, i18n.Errorf("%s: the API answered with the code %d: %s", ix.Name, int(*data.Status), data.Message)
	}
	var rows []hdbitsRow
	if err := json.Unmarshal(data.Data, &rows); err != nil {
		return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
	}
	freeOnly, useNames := ix.flag("freeleechOnly"), ix.flag("useFilenames")
	var out []model.Release
	for _, row := range rows {
		if freeOnly && row.FreeLeech != "yes" {
			continue
		}
		id := string(row.ID)
		title := row.Name
		// the release name for XXX content and full discs
		if row.TypeCategory != 7 && row.TypeMedium != 1 && useNames && strings.TrimSpace(row.FileName) != "" {
			title = replaceFold(row.FileName, ".torrent", "")
		}
		r := model.Release{
			GUID: "HDBits-" + id, Title: title, Size: int64(row.Size),
			Categories: cats.newznab(strconv.Itoa(int(row.TypeCategory))), InfoHash: row.Hash,
			DownloadURL: ix.base() + "download.php?" + url.Values{"id": {id}, "passkey": {ix.setting("passkey")}}.Encode(),
			InfoURL:     ix.base() + "details.php?id=" + url.QueryEscape(id),
			Seeders:     int(row.Seeders), Grabs: int(row.TimesComplete), Files: int(row.NumFiles),
			Peers:                int(row.Leechers + row.Seeders),
			DownloadVolumeFactor: hdbitsDownloadFactor(row), UploadVolumeFactor: 1,
		}
		if row.TypeCategory == 7 { // 100% neutral leech: all XXX content
			r.UploadVolumeFactor = 0
		}
		r.PublishDate = parseDate(row.Added)
		if row.Imdb != nil && row.Imdb.ID > 0 {
			r.ImdbID = fmt.Sprintf("tt%07d", int(row.Imdb.ID))
		}
		out = append(out, r)
	}
	return out, nil
}

// hdbitsDownloadFactor is the share of the download counted
// (HDBitsParser.GetDownloadVolumeFactor).
func hdbitsDownloadFactor(row hdbitsRow) float64 {
	switch {
	case row.FreeLeech == "yes":
		return 0
	case row.TypeCategory == 7: // 100% neutral leech: all XXX content
		return 0
	// 50% free leech: full discs, remuxes, captures, internal encodes, TV and documentaries
	case row.TypeMedium == 1 || row.TypeMedium == 5 || row.TypeMedium == 4 || row.TypeOrigin == 1 || row.TypeCategory == 2 || row.TypeCategory == 3:
		return 0.5
	}
	return 1
}

// replaceFold replaces old in s, ignoring the case.
func replaceFold(s, old, repl string) string {
	if i := strings.Index(strings.ToLower(s), strings.ToLower(old)); i >= 0 {
		return s[:i] + repl + replaceFold(s[i+len(old):], old, repl)
	}
	return s
}

// parseDate reads the dates of the APIs: RFC 3339, with an offset without
// colon (+0000), or "2006-01-02 15:04:05" in UTC.
func parseDate(s string) time.Time {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05-0700", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// doBody sends a request with a body of the given type.
func (ix *Indexer) doBody(ctx context.Context, method, link, contentType string, body []byte, hdr http.Header) (*http.Response, []byte, error) {
	h := http.Header{"Content-Type": {contentType}}
	for k, v := range hdr {
		h[k] = v
	}
	return ix.send(ctx, method, link, bytes.NewReader(body), h)
}
