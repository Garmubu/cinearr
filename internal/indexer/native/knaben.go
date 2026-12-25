package native

// Knaben, a public search engine over many torrent sites, without an account.
//
// Ported from Prowlarr (src/NzbDrone.Core/Indexers/Definitions/Knaben.cs)
// at commit 3b8f0d5dffdf150ea70ae07db0c80c9fc3bce792. Only the categories
// of films and series are kept.

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"cinearr/internal/i18n"
	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
	"cinearr/internal/rx"
	"cinearr/internal/torrent"
)

// knabenAPI is ApiSearchEndpoint (a variable for the tests).
var knabenAPI = "https://api.knaben.org/v1"

// knabenZone is KnabenParser.DateTimezoneRegex.
var knabenZone = rx.MustCompile(`[+-]\d{2}:\d{2}$`, 0)

func init() {
	var cats catMap
	cats.addDesc("2000000", catTV, "TV")
	cats.addDesc("2001000", catTVHD, "TV HD")
	cats.addDesc("2002000", catTVSD, "TV SD")
	cats.addDesc("2003000", catTVUHD, "TV UHD")
	cats.addDesc("2004000", catTVDocumentary, "Documentary")
	cats.addDesc("2005000", catTVForeign, "TV Foreign")
	cats.addDesc("2006000", catTVSport, "Sport")
	cats.addDesc("2007000", catTVOther, "Cartoon")
	cats.addDesc("2008000", catTVOther, "TV Other")
	cats.addDesc("3000000", catMovies, "Movies")
	cats.addDesc("3001000", catMoviesHD, "Movies HD")
	cats.addDesc("3002000", catMoviesSD, "Movies SD")
	cats.addDesc("3003000", catMoviesUHD, "Movies UHD")
	cats.addDesc("3004000", catMoviesDVD, "Movies DVD")
	cats.addDesc("3005000", catMoviesForeign, "Movies Foreign")
	cats.addDesc("3006000", catMoviesForeign, "Movies Bollywood")
	cats.addDesc("3007000", catMovies3D, "Movies 3D")
	cats.addDesc("3008000", catMoviesOther, "Movies Other")
	cats.addDesc("6000000", catTVAnime, "Anime")
	cats.addDesc("6001000", catTVAnime, "Anime Subbed")
	cats.addDesc("6002000", catTVAnime, "Anime Dubbed")
	cats.addDesc("6003000", catTVAnime, "Anime Dual audio")
	cats.addDesc("6004000", catTVAnime, "Anime Raw")
	cats.addDesc("6008000", catTVAnime, "Anime non-english translated")

	d := &Definition{
		ID: "knaben", Name: "Knaben", Description: "Knaben is a Public torrent meta-search engine", Language: "en-US",
		Links: []string{"https://knaben.org/"}, Upstream: "knaben",
		Caps:      Caps{Movie: true, TV: true},
		RateLimit: 2 * time.Second, // the default of HttpIndexerBase
	}
	d.search = func(ctx context.Context, ix *Indexer, q cardigann.Query) ([]model.Release, error) {
		body, err := knabenBody(q, cats)
		if err != nil {
			return nil, err
		}
		resp, data, err := ix.postJSON(ctx, knabenAPI, body, http.Header{"Accept": {"application/json"}})
		if err != nil {
			return nil, err
		}
		return knabenParse(ix, resp, data, cats)
	}
	register(d)
}

// knabenRequest is the search sent to the API, its fields in the order of
// KnabenRequestGenerator.CreateRequest.
type knabenRequest struct {
	OrderBy        string `json:"order_by"`
	OrderDirection string `json:"order_direction"`
	From           int    `json:"from"`
	Size           int    `json:"size"`
	HideUnsafe     bool   `json:"hide_unsafe"`
	SearchType     string `json:"search_type,omitempty"`
	SearchField    string `json:"search_field,omitempty"`
	Query          string `json:"query,omitempty"`
	Categories     []int  `json:"categories,omitempty"`
}

func knabenBody(q cardigann.Query, cats catMap) ([]byte, error) {
	r := knabenRequest{OrderBy: "date", OrderDirection: "desc", Size: 100, HideUnsafe: true}
	term := sanitize(q.Keywords)
	if q.TV {
		term = tvTerm(q)
	}
	if term = strings.TrimSpace(term); term != "" {
		r.SearchType, r.SearchField, r.Query = "100%", "title", term
	}
	for _, c := range cats.trackers(q.Categories) {
		n, _ := strconv.Atoi(c)
		r.Categories = append(r.Categories, n)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	err := enc.Encode(r)
	return bytes.TrimSpace(b.Bytes()), err
}

// knabenHit is a torrent of the API (KnabenRelease).
type knabenHit struct {
	Title      string    `json:"title"`
	Categories []flexInt `json:"categoryId"`
	Hash       string    `json:"hash"`
	Details    string    `json:"details"`
	Link       string    `json:"link"`
	Magnet     string    `json:"magnetUrl"`
	Bytes      flexInt   `json:"bytes"`
	Seeders    flexInt   `json:"seeders"`
	Peers      flexInt   `json:"peers"` // the leechers
	Date       string    `json:"date"`
}

// knabenParse reads an answer of the API (KnabenParser.ParseResponse).
func knabenParse(ix *Indexer, resp *http.Response, body []byte, cats catMap) ([]model.Release, error) {
	if resp.StatusCode != http.StatusOK {
		return nil, i18n.Errorf("%s: HTTP answer %d", ix.Name, resp.StatusCode)
	}
	var data struct {
		Hits []knabenHit `json:"hits"`
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "application/json") || json.Unmarshal(body, &data) != nil {
		return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
	}
	var out []model.Release
	for _, h := range data.Hits {
		if h.Seeders <= 0 {
			continue
		}
		r := model.Release{
			GUID: cmp.Or(h.Details, h.Magnet, h.Link), InfoURL: h.Details, Title: h.Title, MagnetURL: strings.TrimSpace(h.Magnet), InfoHash: h.Hash,
			Size: int64(h.Bytes), Seeders: int(h.Seeders), Peers: int(h.Peers + h.Seeders), PublishDate: knabenDate(h.Date),
			UploadVolumeFactor: 1,
		}
		// The link leads to another site, whose page or protection may answer
		// instead of the .torrent: the magnet comes first when there is one.
		if r.MagnetURL == "" {
			r.DownloadURL = strings.TrimSpace(h.Link)
		}
		if r.MagnetURL == "" && r.DownloadURL == "" && r.InfoHash == "" {
			continue // nothing to download
		}
		if mg, err := torrent.ParseMagnet(r.MagnetURL); err == nil && r.InfoHash == "" {
			r.InfoHash = mg.InfoHash
		}
		for _, c := range h.Categories {
			for _, n := range cats.newznab(strconv.Itoa(int(c))) {
				if !slices.Contains(r.Categories, n) {
					r.Categories = append(r.Categories, n)
				}
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// knabenDate reads a date, some of which have no time zone (+01:00 then).
func knabenDate(s string) time.Time {
	if s = strings.TrimSpace(s); s != "" && !strings.HasSuffix(s, "Z") && !knabenZone.MatchString(s) {
		s += "+01:00"
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05Z07:00"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}
