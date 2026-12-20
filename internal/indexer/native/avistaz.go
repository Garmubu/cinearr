package native

// The AvistaZ family of private trackers: AvistaZ, PrivateHD, CinemaZ,
// ExoticaZ and AnimeZ share one API (api/v1/jackett).
//
// Ported from Prowlarr (src/NzbDrone.Core/Indexers/Definitions) at commit
// 51c6aab6474b4c24578b015a620e46743ea5d78b: Avistaz/AvistazBase.cs,
// Avistaz/AvistazRequestGenerator.cs, Avistaz/AvistazParserBase.cs,
// Avistaz/AvistazApi.cs, Avistaz/AvistazSettings.cs, AvistaZ.cs,
// PrivateHD.cs, CinemaZ.cs, ExoticaZ.cs and AnimeZ.cs.

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"cinearr/internal/i18n"
	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
)

// avistazPageSize is PageSize of AvistazBase.
const avistazPageSize = 50

// avistazFlavour holds what a site of the family changes.
type avistazFlavour struct {
	cats catMap
	// params replaces the basic parameters (AnimeZ).
	params func(ix *Indexer, cats catMap, q cardigann.Query) params
	// episode is the search of an episode (AvistaZ: E323 without season).
	episode func(q cardigann.Query) string
	// categories reads the categories of a row (default: type and quality).
	categories func(cats catMap, r *avistazRow) []int
	// title reads the title of a row (default: file_name).
	title func(r *avistazRow) string
	// bearerDownload sends the session with the downloads (AnimeZ).
	bearerDownload bool
}

func avistazSettings() []cardigann.SettingsField {
	return []cardigann.SettingsField{
		{Name: "username", Type: "text", Label: "Username"},
		{Name: "password", Type: "password", Label: "Password"},
		{Name: "pid", Type: "password", Label: "PID"},
		{Name: "info", Type: "info", Default: "The PID is on the “My Account” or “My Profile” page of the site. The API is available from the Member rank."},
		{Name: "freeleechOnly", Type: "checkbox", Label: "Freeleech only", Default: "false"},
	}
}

// videoCats is the category mapping of AvistaZ, PrivateHD and CinemaZ.
func videoCats() catMap {
	var m catMap
	for _, c := range []int{catMovies, catMoviesUHD, catMoviesHD, catMoviesSD} {
		m.add("1", c)
	}
	for _, c := range []int{catTV, catTVUHD, catTVHD, catTVSD} {
		m.add("2", c)
	}
	return m
}

func avistazDefinition(id, name, link, description string, caps Caps, fl avistazFlavour) *Definition {
	d := &Definition{
		ID: id, Name: name, Description: description, Language: "en-US", Private: true,
		Links: []string{link}, Settings: avistazSettings(), Caps: caps,
		RateLimit: 6100 * time.Millisecond, Upstream: "avistaz",
		required: []string{"username", "password", "pid"},
	}
	d.search = func(ctx context.Context, ix *Indexer, q cardigann.Query) ([]model.Release, error) {
		return avistazSearch(ctx, ix, q, &fl)
	}
	if fl.bearerDownload {
		d.download = avistazDownload
	}
	return d
}

func init() {
	// AvistaZ.cs: episodes without season (Running Man E323)
	avistaz := avistazFlavour{cats: videoCats(), episode: func(q cardigann.Query) string {
		if q.Season <= 0 && q.Episode > 0 {
			return fmt.Sprintf("E%d", q.Episode)
		}
		return q.EpisodeString()
	}}

	// ExoticaZ.cs: the categories of the site
	var exoticaz catMap
	exoticaz.add("1", catXXXx264)     // Video Clip
	exoticaz.add("2", catXXXPack)     // Video Pack
	exoticaz.add("3", catXXXPack)     // Siterip Pack
	exoticaz.add("4", catXXXPack)     // Pornstar Pack
	exoticaz.add("5", catXXXDVD)      // DVD
	exoticaz.add("6", catXXXx264)     // BluRay
	exoticaz.add("7", catXXXImageSet) // Photo Pack
	exoticaz.add("8", catXXXImageSet) // Books & Magazines

	// AnimeZ.cs: categories by format, its own parameters and titles
	var animez catMap
	animez.add("TV", catTVAnime)
	animez.add("TV_SHORT", catTVAnime)
	animez.add("MOVIE", catMovies)
	animez.add("SPECIAL", catTVAnime)
	animez.add("OVA", catTVAnime)
	animez.add("ONA", catTVAnime)
	animez.add("MUSIC", catTVAnime)
	animez.add("MANGA", catBooksComics)
	animez.add("NOVEL", catBooksForeign)
	animez.add("ONE_SHOT", catBooksForeign)

	register(
		avistazDefinition("avistaz", "AvistaZ", "https://avistaz.to/", "Aka AsiaTorrents",
			Caps{Movie: true, TV: true, MovieImdb: true, MovieTmdb: true, TVImdb: true, TVTvdb: true}, avistaz),
		avistazDefinition("privatehd", "PrivateHD", "https://privatehd.to/",
			"PrivateHD (PHD) is a Private Torrent Tracker for HD MOVIES / TV and the sister-site of AvistaZ, CinemaZ, ExoticaZ, and AnimeZ",
			Caps{Movie: true, TV: true, MovieImdb: true, MovieTmdb: true, TVImdb: true, TVTvdb: true}, avistazFlavour{cats: videoCats()}),
		avistazDefinition("cinemaz", "CinemaZ", "https://cinemaz.to/",
			"CinemaZ (EuTorrents) is a Private Torrent Tracker for FOREIGN NON-ASIAN MOVIES.",
			Caps{Movie: true, TV: true, MovieImdb: true, TVImdb: true}, avistazFlavour{cats: videoCats()}),
		avistazDefinition("exoticaz", "ExoticaZ", "https://exoticaz.to/",
			"ExoticaZ (YourExotic) is a Private Torrent Tracker for 3X",
			Caps{}, avistazFlavour{cats: exoticaz, categories: func(cats catMap, r *avistazRow) []int {
				var out []int
				for _, k := range r.categoryKeys() {
					out = append(out, cats.newznab(k)...)
				}
				return out
			}}),
		avistazDefinition("animez", "AnimeZ", "https://animez.to/",
			"AnimeZ (ex-AnimeTorrents) is a Private Torrent Tracker for ANIME / MANGA",
			Caps{Movie: true, TV: true}, avistazFlavour{cats: animez, bearerDownload: true,
				params: func(ix *Indexer, cats catMap, q cardigann.Query) params {
					p := params{{"limit", strconv.Itoa(avistazPageSize)}}
					for _, c := range cats.trackers(q.Categories) {
						p.add("format[]", c)
					}
					if ix.flag("freeleechOnly") {
						p.add("freeleech", "1")
					}
					return p
				},
				categories: func(cats catMap, r *avistazRow) []int { return cats.newznab(r.Format) },
				title: func(r *avistazRow) string {
					if strings.TrimSpace(r.ReleaseTitle) != "" {
						return r.ReleaseTitle
					}
					return r.FileName
				}}),
	)
}

// avistazRow is a torrent of the API (AvistazRelease).
type avistazRow struct {
	URL          string          `json:"url"`
	Download     string          `json:"download"`
	Category     json.RawMessage `json:"category"`
	MovieTV      *avistazIDs     `json:"movie_tv"`
	CreatedAtISO string          `json:"created_at_iso"`
	FileName     string          `json:"file_name"`
	ReleaseTitle string          `json:"release_title"`
	InfoHash     string          `json:"info_hash"`
	Leech        flexInt         `json:"leech"`
	Completed    flexInt         `json:"completed"`
	Seed         flexInt         `json:"seed"`
	FileSize     flexInt         `json:"file_size"`
	FileCount    flexInt         `json:"file_count"`
	DownloadMul  *float64        `json:"download_multiply"`
	UploadMul    *float64        `json:"upload_multiply"`
	VideoQuality string          `json:"video_quality"`
	Type         string          `json:"type"`
	Format       string          `json:"format"`
}

type avistazIDs struct {
	Tmdb flexString `json:"tmdb"`
	Tvdb flexString `json:"tvdb"`
	Imdb flexString `json:"imdb"`
}

// categoryKeys are the keys of the category object of a row (ExoticaZ).
func (r *avistazRow) categoryKeys() []string {
	var m map[string]json.RawMessage
	if json.Unmarshal(r.Category, &m) != nil {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// avistazCategories are the categories of a row by its type and its video
// quality (AvistazParserBase.ParseCategories). Prowlarr fails the whole
// answer on an unknown type; here the row only has no category.
func avistazCategories(_ catMap, r *avistazRow) []int {
	hd := r.VideoQuality == "1080p" || r.VideoQuality == "1080i" || r.VideoQuality == "720p"
	switch strings.ToUpper(r.Type) {
	case "MOVIE":
		switch {
		case hd:
			return []int{catMoviesHD}
		case r.VideoQuality == "2160p":
			return []int{catMoviesUHD}
		}
		return []int{catMoviesSD}
	case "TV-SHOW":
		switch {
		case hd:
			return []int{catTVHD}
		case r.VideoQuality == "2160p":
			return []int{catTVUHD}
		}
		return []int{catTVSD}
	case "MUSIC":
		return []int{catAudio}
	}
	return nil
}

// avistazParams are the basic parameters of a search
// (AvistazRequestGenerator.GetBasicSearchParameters).
func avistazParams(ix *Indexer, cats catMap, q cardigann.Query) params {
	typ := "0"
	if t := cats.trackers(q.Categories); len(t) == 1 {
		typ = t[0]
	}
	p := params{{"in", "1"}, {"type", typ}, {"limit", strconv.Itoa(avistazPageSize)}}
	if ix.flag("freeleechOnly") {
		p.add("discount[]", "1")
	}
	// resolution filter, when no parent category is asked
	has := func(c ...int) bool {
		for _, x := range c {
			if slices.Contains(q.Categories, x) {
				return true
			}
		}
		return false
	}
	if !has(catMovies, catTV, catAudio) {
		if has(catMoviesUHD, catTVUHD) {
			p.add("video_quality[]", "6") // 2160p
		}
		if has(catMoviesHD, catTVHD) {
			p.add("video_quality[]", "2") // 720p
			p.add("video_quality[]", "7") // 1080i
			p.add("video_quality[]", "3") // 1080p
		}
		if has(catMoviesSD, catTVSD) {
			p.add("video_quality[]", "1") // SD
		}
	}
	return p
}

func avistazSearch(ctx context.Context, ix *Indexer, q cardigann.Query, fl *avistazFlavour) ([]model.Release, error) {
	caps := ix.Def.Caps
	// HttpIndexerBase.Fetch: a search by an id the site does not know is skipped
	if q.TV && (q.ImdbID != "" && !caps.TVImdb || q.TvdbID > 0 && !caps.TVTvdb) ||
		!q.TV && (q.ImdbID != "" && !caps.MovieImdb || q.TmdbID > 0 && !caps.MovieTmdb) {
		return nil, nil
	}
	p := fl.params
	if p == nil {
		p = avistazParams
	}
	pr := p(ix, fl.cats, q)
	episode := q.EpisodeString
	if fl.episode != nil {
		episode = func() string { return fl.episode(q) }
	}
	switch imdb := fullImdb(q.ImdbID); {
	case q.TV && imdb != "":
		pr.add("imdb", imdb)
		pr.add("search", strings.TrimSpace(episode()))
	case q.TV && q.TvdbID > 0:
		pr.add("tvdb", strconv.Itoa(q.TvdbID))
		pr.add("search", strings.TrimSpace(episode()))
	case q.TV:
		pr.add("search", strings.TrimSpace(sanitize(q.Keywords)+" "+episode()))
	case imdb != "":
		pr.add("imdb", imdb)
	case q.TmdbID > 0:
		pr.add("tmdb", strconv.Itoa(q.TmdbID))
	default:
		pr.add("search", strings.TrimSpace(sanitize(q.Keywords)))
	}
	link := ix.base() + "api/v1/jackett/torrents?" + pr.encode()

	resp, body, err := ix.avistazGet(ctx, link, "application/json")
	if err != nil {
		return nil, err
	}
	return avistazParse(ix, resp, body, fl)
}

// avistazGet sends a request with the session, logging in first when there
// is none and again when the site asks for it (401 or 412).
func (ix *Indexer) avistazGet(ctx context.Context, link, accept string) (*http.Response, []byte, error) {
	var resp *http.Response
	var body []byte
	for try := 0; try < 2; try++ {
		token, err := ix.avistazToken(ctx, try > 0)
		if err != nil {
			return nil, nil, err
		}
		resp, body, err = ix.do(ctx, http.MethodGet, link, nil, http.Header{
			"Accept":        {accept},
			"Authorization": {"Bearer " + token},
		})
		if err != nil {
			return nil, nil, err
		}
		if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusPreconditionFailed {
			break
		}
	}
	return resp, body, nil
}

// avistazToken returns the session, logging in when there is none or when
// renew is set (AvistazBase.GetToken).
func (ix *Indexer) avistazToken(ctx context.Context, renew bool) (string, error) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if ix.token != "" && !renew {
		return ix.token, nil
	}
	form := url.Values{
		"username": {ix.setting("username")},
		"password": {ix.setting("password")},
		"pid":      {ix.setting("pid")},
	}
	resp, body, err := ix.do(ctx, http.MethodPost, ix.base()+"api/v1/jackett/auth", form, http.Header{"Accept": {"application/json"}})
	if err != nil {
		return "", err
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusUnprocessableEntity:
		return "", ix.avistazAuthError(body)
	case resp.StatusCode == http.StatusTooManyRequests:
		return "", i18n.Errorf("%s: too many requests, try again later", ix.Name)
	case resp.StatusCode != http.StatusOK:
		return "", i18n.Errorf("%s: HTTP answer %d", ix.Name, resp.StatusCode)
	}
	var auth struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(body, &auth) != nil || auth.Token == "" {
		return "", i18n.Errorf("%s: invalid JSON answer", ix.Name)
	}
	ix.token = auth.Token
	return ix.token, nil
}

// avistazAuthError is the refusal of the credentials, with the message of
// the site when it gives one.
func (ix *Indexer) avistazAuthError(body []byte) error {
	var e struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &e) == nil && strings.TrimSpace(e.Message) != "" {
		return i18n.Errorf("%s: login refused: %s", ix.Name, strings.TrimSpace(e.Message))
	}
	return i18n.Errorf("%s: credentials refused (HTTP 401)", ix.Name)
}

// avistazParse reads an answer of the API (AvistazParserBase.ParseResponse).
func avistazParse(ix *Indexer, resp *http.Response, body []byte, fl *avistazFlavour) ([]model.Release, error) {
	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil, nil
	case http.StatusTooManyRequests:
		return nil, i18n.Errorf("%s: too many requests, try again later", ix.Name)
	case http.StatusUnauthorized:
		return nil, ix.avistazAuthError(body)
	case http.StatusOK:
	default:
		return nil, i18n.Errorf("%s: HTTP answer %d", ix.Name, resp.StatusCode)
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "application/json") {
		return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
	}
	var data struct {
		Data []avistazRow `json:"data"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
	}
	categories, title := fl.categories, fl.title
	if categories == nil {
		categories = avistazCategories
	}
	if title == nil {
		title = func(r *avistazRow) string { return r.FileName }
	}
	out := make([]model.Release, 0, len(data.Data))
	for i := range data.Data {
		row := &data.Data[i]
		r := model.Release{
			GUID: row.URL, InfoURL: row.URL, Title: title(row), DownloadURL: row.Download,
			Categories: categories(fl.cats, row), InfoHash: row.InfoHash,
			Size: int64(row.FileSize), Files: int(row.FileCount), Grabs: int(row.Completed),
			Seeders: int(row.Seed), Peers: int(row.Leech + row.Seed),
			DownloadVolumeFactor: 1, UploadVolumeFactor: 1,
			MinimumRatio: 1, MinimumSeedTime: 259200, // 72 hours
		}
		if row.DownloadMul != nil {
			r.DownloadVolumeFactor = *row.DownloadMul
		}
		if row.UploadMul != nil {
			r.UploadVolumeFactor = *row.UploadMul
		}
		if t, err := time.Parse(time.RFC3339, row.CreatedAtISO); err == nil {
			r.PublishDate = t.UTC()
		}
		if row.FileSize > 0 {
			gb := float64(row.FileSize) / (1024 * 1024 * 1024)
			if gb > 50 {
				r.MinimumSeedTime = int64(100*math.Log(gb)-219.2023) * 3600
			} else {
				r.MinimumSeedTime = 259200 + int64(gb*7200)
			}
		}
		if row.MovieTV != nil {
			r.ImdbID = fullImdb(string(row.MovieTV.Imdb))
			r.TmdbID, _ = strconv.Atoi(strings.TrimSpace(string(row.MovieTV.Tmdb)))
		}
		out = append(out, r)
	}
	slices.SortStableFunc(out, func(a, b model.Release) int { return b.PublishDate.Compare(a.PublishDate) })
	return out, nil
}

// avistazDownload fetches a .torrent with the session, logging in again
// once when it is refused (AnimeZ.Download).
func avistazDownload(ctx context.Context, ix *Indexer, link string) (*cardigann.DownloadResult, error) {
	resp, body, err := ix.avistazGet(ctx, link, "application/json")
	if err != nil {
		return nil, err
	}
	return ix.torrentFrom(resp, body)
}

// flexInt reads a JSON number or a number written as a string; null and
// anything else read as 0.
type flexInt int64

func (n *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		*n = flexInt(v)
	} else if f, err := strconv.ParseFloat(s, 64); err == nil {
		*n = flexInt(f)
	} else {
		*n = 0
	}
	return nil
}

// flexString reads a JSON string or number as text.
type flexString string

func (s *flexString) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	switch x := v.(type) {
	case string:
		*s = flexString(x)
	case float64:
		*s = flexString(strconv.FormatFloat(x, 'f', -1, 64))
	default:
		*s = ""
	}
	return nil
}
