package native

// Xthor, a French private tracker with a JSON API reached with the passkey.
//
// Ported from Prowlarr (src/NzbDrone.Core/Indexers/Definitions/Xthor) at
// commit 51c6aab6474b4c24578b015a620e46743ea5d78b: Xthor.cs,
// XthorRequestGenerator.cs, XthorParser.cs, XthorResponse.cs,
// XthorSettings.cs and XthorProperties.cs. Prowlarr marks this code as
// obsolete ("Moved to YML for Cardigann v5") but publishes no YAML
// definition for the site.

import (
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
)

var (
	// XthorRequestGenerator: anime episodes searched as " E12"
	xthorAnimeEpisode = rx.MustCompile(` ([0-9]+)`, 0)
	// XthorParser: the MULTI keyword of the names
	xthorMulti = rx.MustCompile(`(?i)([\.\- ])MULTI([\.\- ])`, 0)
)

func init() {
	var cats catMap
	// Movies
	cats.add("118", catMoviesBluRay) // Films 2160p/Bluray
	cats.add("119", catMoviesBluRay) // Films 2160p/Remux
	cats.add("107", catMoviesUHD)    // Films 2160p/x265
	cats.add("1", catMoviesBluRay)   // Films 1080p/BluRay
	cats.add("2", catMoviesBluRay)   // Films 1080p/Remux
	cats.add("100", catMoviesHD)     // Films 1080p/x265
	cats.add("4", catMoviesHD)       // Films 1080p/x264
	cats.add("5", catMoviesHD)       // Films 720p/x264
	cats.add("7", catMoviesSD)       // Films SD/x264
	cats.add("3", catMovies3D)       // Films 3D
	cats.add("6", catMoviesSD)       // Films XviD
	cats.add("8", catMoviesDVD)      // Films DVD
	cats.add("122", catMoviesHD)     // Films HDTV
	cats.add("94", catMoviesWEBDL)   // Films WEBDL
	cats.add("95", catMoviesWEBDL)   // Films WEBRiP
	cats.add("12", catTVDocumentary) // Films Documentaire
	cats.add("31", catMoviesOther)   // Films Animation
	cats.add("33", catMoviesOther)   // Films Spectacle
	cats.add("125", catTVSport)      // Films Sports
	cats.add("20", catAudioVideo)    // Films Concerts, Clips
	cats.add("9", catMoviesOther)    // Films VOSTFR
	// TV / Series
	cats.add("104", catTVOther)       // Series BluRay
	cats.add("13", catTVOther)        // Series Pack VF
	cats.add("15", catTVHD)           // Series HD VF
	cats.add("14", catTVSD)           // Series SD VF
	cats.add("98", catTVOther)        // Series Pack VOSTFR
	cats.add("17", catTVHD)           // Series HD VOSTFR
	cats.add("16", catTVSD)           // Series SD VOSTFR
	cats.add("101", catTVAnime)       // Series Packs Anime
	cats.add("32", catTVAnime)        // Series Animes
	cats.add("110", catTVAnime)       // Series Anime VOSTFR
	cats.add("123", catTVOther)       // Series Animation
	cats.add("109", catTVDocumentary) // Series DOC
	cats.add("34", catTVOther)        // Series Sport
	cats.add("30", catTVOther)        // Series Emission TV
	// XxX / MISC
	for _, c := range []string{"36", "105", "114", "115", "113", "120"} {
		cats.add(c, catXXX)
	}
	// Books / Livres
	cats.add("24", catBooksEBook)      // Livres Romans
	cats.add("124", catAudioAudiobook) // Livres Audio Books
	cats.add("96", catBooksMags)       // Livres Magazines
	cats.add("99", catBooksOther)      // Livres Bandes dessinées
	cats.add("116", catBooksEBook)     // Livres Romans Jeunesse
	cats.add("102", catBooksComics)    // Livres Comics
	cats.add("103", catBooksOther)     // Livres Mangas
	// SOFTWARE / Logiciels
	cats.add("25", catPCGames)         // Logiciels Jeux PC
	cats.add("27", catConsolePS3)      // Logiciels Playstation
	cats.add("111", catPCMac)          // Logiciels Jeux MAC
	cats.add("26", catConsoleXBox360)  // Logiciels XboX
	cats.add("112", catPC)             // Logiciels Jeux Linux
	cats.add("28", catConsoleWii)      // Logiciels Nintendo
	cats.add("29", catConsoleNDS)      // Logiciels NDS
	cats.add("117", catPC)             // Logiciels ROM
	cats.add("21", catPC)              // Logiciels Applis PC
	cats.add("22", catPCMac)           // Logiciels Applis Mac
	cats.add("23", catPCMobileAndroid) // Logiciels Smartphone

	accents := cardigann.OrderedStrings{
		{Key: "0", Value: "All languages"},
		{Key: "1", Value: "VFF (French from France)"},
		{Key: "2", Value: "VFQ (French from Quebec)"},
		{Key: "47", Value: "VF2 (French from France and Quebec)"},
		{Key: "3", Value: "EN"}, {Key: "4", Value: "JP"}, {Key: "5", Value: "ES"}, {Key: "6", Value: "DE"},
		{Key: "7", Value: "CH"}, {Key: "8", Value: "IT"}, {Key: "9", Value: "KR"}, {Key: "10", Value: "DK"},
		{Key: "11", Value: "RU"}, {Key: "12", Value: "PT"}, {Key: "13", Value: "IN"}, {Key: "14", Value: "NL"},
		{Key: "15", Value: "SE"}, {Key: "16", Value: "NO"}, {Key: "17", Value: "TH"}, {Key: "18", Value: "HE"},
		{Key: "19", Value: "PE"}, {Key: "20", Value: "AR"}, {Key: "21", Value: "TR"}, {Key: "22", Value: "HU"},
		{Key: "23", Value: "PL"}, {Key: "24", Value: "FI"}, {Key: "25", Value: "ID"}, {Key: "26", Value: "RO"},
		{Key: "27", Value: "MY"}, {Key: "28", Value: "EE"}, {Key: "29", Value: "IS"}, {Key: "30", Value: "GR"},
		{Key: "31", Value: "RS"}, {Key: "32", Value: "NOB"}, {Key: "33", Value: "UA"}, {Key: "34", Value: "BG"},
		{Key: "35", Value: "PH"}, {Key: "36", Value: "XH"}, {Key: "37", Value: "KU"}, {Key: "38", Value: "BE"},
		{Key: "39", Value: "AM"}, {Key: "40", Value: "BO"}, {Key: "41", Value: "MA"}, {Key: "42", Value: "TE"},
		{Key: "43", Value: "BA"}, {Key: "44", Value: "CT"}, {Key: "45", Value: "CZ"}, {Key: "46", Value: "AF"},
	}
	pages := cardigann.OrderedStrings{{Key: "1", Value: "1"}, {Key: "2", Value: "2"}, {Key: "3", Value: "3"}, {Key: "4", Value: "4"}}

	d := &Definition{
		ID: "xthor", Name: "Xthor", Description: "Xthor is a general Private torrent site",
		Language: "fr-FR", Private: true, Links: []string{"https://api.xthor.tk/"},
		Caps:      Caps{Movie: true, TV: true, MovieTmdb: true},
		RateLimit: 2500 * time.Millisecond, Upstream: "xthor",
		required: []string{"passkey"},
		Settings: []cardigann.SettingsField{
			{Name: "passkey", Type: "password", Label: "Passkey"},
			{Name: "freeleechOnly", Type: "checkbox", Label: "Freeleech only", Default: "false"},
			{Name: "accent", Type: "select", Label: "Audio language", Default: "0", Options: accents},
			{Name: "enhancedFrenchAccent", Type: "checkbox", Label: "Also search VF2 with VFF or VFQ", Default: "false"},
			{Name: "needMultiReplacement", Type: "checkbox", Label: "Replace the MULTI keyword", Default: "false"},
			{Name: "multiReplacement", Type: "text", Label: "Replacement for MULTI"},
			{Name: "subReplacement", Type: "text", Label: "Replacement for VOSTFR and SUBFRENCH"},
			{Name: "enhancedAnime", Type: "checkbox", Label: "Search anime episodes as EXXX", Default: "true"},
			{Name: "byPassPageForTmDbid", Type: "checkbox", Label: "One page only for TMDB searches", Default: "true"},
			{Name: "maxPages", Type: "select", Label: "Number of pages", Default: "1", Options: pages},
		},
	}
	d.search = func(ctx context.Context, ix *Indexer, q cardigann.Query) ([]model.Release, error) {
		return xthorSearch(ctx, ix, q, cats)
	}
	register(d)
}

// xthorURL is the address of one page of a search
// (XthorRequestGenerator.GetPagedRequests).
func xthorURL(ix *Indexer, cats catMap, term string, categories []int, page int, tmdbid string, forcedAccent int) string {
	trackerCats := cats.trackers(categories)
	p := params{{"passkey", ix.setting("passkey")}}
	if tmdbid != "" {
		p.add("tmdbid", tmdbid)
	} else if strings.TrimSpace(term) != "" {
		term = strings.ReplaceAll(term, "'", "") // America's Next Top Model
		if ix.flag("enhancedAnime") && (slices.Contains(trackerCats, "101") || slices.Contains(trackerCats, "32") || slices.Contains(trackerCats, "110")) {
			term = xthorAnimeEpisode.ReplaceAllString(term, " E$1")
		}
		p.add("search", term)
	}
	if ix.flag("freeleechOnly") {
		p.add("freeleech", "1")
	}
	if len(trackerCats) > 0 {
		p.add("category", strings.Join(trackerCats, "+"))
	}
	accent := ix.number("accent", 0)
	if accent >= 1 && forcedAccent == 0 {
		p.add("accent", strconv.Itoa(accent))
	}
	if forcedAccent != 0 {
		p.add("accent", strconv.Itoa(forcedAccent))
	}
	if page > 0 {
		p.add("page", strconv.Itoa(page))
	}
	return strings.TrimRight(ix.base(), "/") + "?" + p.encode()
}

func xthorSearch(ctx context.Context, ix *Indexer, q cardigann.Query, cats catMap) ([]model.Release, error) {
	// HttpIndexerBase.Fetch: a search by an id the site does not know is skipped
	if q.ImdbID != "" || q.TvdbID > 0 || q.TV && q.TmdbID > 0 {
		return nil, nil
	}
	term, tmdbid := sanitize(q.Keywords), ""
	if q.TV {
		term = tvTerm(q)
	} else if q.TmdbID > 0 {
		tmdbid = strconv.Itoa(q.TmdbID)
	}
	// GetSearchRequestsCommon: the pages, and VF2 with VFF or VFQ
	accent := ix.number("accent", 0)
	maxPages := min(max(ix.number("maxPages", 1), 1), 4)
	var links []string
	for page := 0; page < maxPages; page++ {
		links = append(links, xthorURL(ix, cats, term, q.Categories, page, tmdbid, 0))
		if ix.flag("enhancedFrenchAccent") && (accent == 1 || accent == 2) {
			links = append(links, xthorURL(ix, cats, term, q.Categories, page, tmdbid, 47))
		}
		if tmdbid != "" && ix.flag("byPassPageForTmDbid") {
			break
		}
	}
	var out []model.Release
	seen := map[string]bool{}
	for _, link := range links {
		rels, err := xthorPage(ctx, ix, link, cats)
		if err != nil {
			return nil, err
		}
		for _, r := range rels {
			if !seen[r.GUID] {
				seen[r.GUID] = true
				out = append(out, r)
			}
		}
	}
	return out, nil
}

// xthorTorrent is a torrent of the API (XthorTorrent).
type xthorTorrent struct {
	ID            flexInt `json:"id"`
	Category      flexInt `json:"category"`
	Seeders       flexInt `json:"seeders"`
	Leechers      flexInt `json:"leechers"`
	Name          string  `json:"name"`
	TimesComplete flexInt `json:"times_completed"`
	Size          flexInt `json:"size"`
	Added         flexInt `json:"added"`
	Freeleech     flexInt `json:"freeleech"`
	Numfiles      flexInt `json:"numfiles"`
	DownloadLink  string  `json:"download_link"`
	TmdbID        flexInt `json:"tmdb_id"`
}

// xthorPage reads one page of results (XthorParser.ParseResponse).
func xthorPage(ctx context.Context, ix *Indexer, link string, cats catMap) ([]model.Release, error) {
	resp, body, err := ix.do(ctx, http.MethodGet, link, nil, http.Header{"Accept": {"text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"}})
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusTooManyRequests:
		return nil, i18n.Errorf("%s: too many requests, try again later", ix.Name)
	default:
		return nil, i18n.Errorf("%s: HTTP answer %d", ix.Name, resp.StatusCode)
	}
	var data struct {
		Error *struct {
			Code flexInt `json:"code"`
		} `json:"error"`
		Torrents []xthorTorrent `json:"torrents"`
	}
	if err := json.Unmarshal(windows1252(body), &data); err != nil {
		return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
	}
	if data.Error != nil {
		switch data.Error.Code {
		case 0, 2, 3: // OK, no results, power saver
		case 1:
			return nil, i18n.Errorf("%s: passkey not found in the database of the tracker", ix.Name)
		case 4:
			return nil, i18n.Errorf("%s: the tracker is under a DDoS attack, its API is disabled", ix.Name)
		case 8:
			return nil, i18n.Errorf("%s: anti-spam protection triggered, space out the requests", ix.Name)
		default:
			return nil, i18n.Errorf("%s: unknown state of the API (code %d)", ix.Name, int(data.Error.Code))
		}
	}
	details := strings.TrimRight(strings.ReplaceAll(ix.base(), "api.", ""), "/") + "/details.php?id="
	multi, sub := ix.setting("multiReplacement"), ix.setting("subReplacement")
	var out []model.Release
	for _, t := range data.Torrents {
		if t.Category == 106 { // hidden torrents
			continue
		}
		name := t.Name
		if ix.flag("needMultiReplacement") {
			name = xthorMulti.ReplaceAllString(name, "$1"+multi+"$2")
		}
		if sub != "" { // VOSTFR and SUBFRENCH replaced with another word
			name = strings.ReplaceAll(strings.ReplaceAll(name, "VOSTFR", sub), "SUBFRENCH", sub)
		}
		info := details + strconv.FormatInt(int64(t.ID), 10)
		r := model.Release{
			Categories: cats.newznab(strconv.FormatInt(int64(t.Category), 10)),
			Title:      name, Seeders: int(t.Seeders), Peers: int(t.Seeders + t.Leechers),
			MinimumRatio: 1, MinimumSeedTime: 345600,
			PublishDate: time.Unix(int64(t.Added), 0).UTC(),
			Size:        int64(t.Size), Grabs: int(t.TimesComplete), Files: int(t.Numfiles),
			UploadVolumeFactor: 1, DownloadVolumeFactor: 1,
			GUID: info, InfoURL: info, DownloadURL: t.DownloadLink, TmdbID: int(t.TmdbID),
		}
		if t.Freeleech == 1 {
			r.DownloadVolumeFactor = 0
		}
		out = append(out, r)
	}
	return out, nil
}
