package native

// FileList (FL), a Romanian private tracker with a JSON API reached with
// the user name and the passkey (150 requests an hour).
//
// Ported from Prowlarr (src/NzbDrone.Core/Indexers/Definitions/FileList)
// at commit 51c6aab6474b4c24578b015a620e46743ea5d78b: FileList.cs,
// FileListRequestGenerator.cs, FileListParser.cs, FileListApi.cs and
// FileListSettings.cs.

import (
	"context"
	"encoding/base64"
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
)

func init() {
	var cats catMap
	cats.addDesc("24", catTVAnime, "Anime")
	cats.addDesc("11", catAudio, "Music")
	cats.addDesc("29", catBooks, "Books")
	cats.addDesc("30", catOther, "Courses")
	cats.addDesc("15", catTV, "Cartoons")
	cats.addDesc("18", catOther, "Various")
	cats.addDesc("16", catBooks, "Docs")
	cats.addDesc("25", catMovies3D, "Movies 3D")
	cats.addDesc("6", catMoviesUHD, "Movies 4K")
	cats.addDesc("26", catMoviesBluRay, "Movies 4K Blu-Ray")
	cats.addDesc("20", catMoviesBluRay, "Movies Blu-Ray")
	cats.addDesc("2", catMoviesDVD, "Movies DVD")
	cats.addDesc("3", catMoviesForeign, "Movies DVD-RO")
	cats.addDesc("4", catMoviesHD, "Movies HD")
	cats.addDesc("19", catMoviesForeign, "Movies HD-RO")
	cats.addDesc("1", catMoviesSD, "Movies SD")
	cats.addDesc("5", catAudioLossless, "FLAC")
	cats.addDesc("10", catConsole, "Games Console")
	cats.addDesc("9", catPCGames, "Games PC")
	cats.addDesc("31", catTVForeign, "K-Drama")
	cats.addDesc("17", catPC, "Linux")
	cats.addDesc("22", catPCMobileOther, "Mobile")
	cats.addDesc("8", catPC, "Apps")
	cats.addDesc("28", catMoviesForeign, "RO Dubbed")
	cats.addDesc("28", catTVForeign, "RO Dubbed")
	cats.addDesc("27", catTVUHD, "TV-Series 4K")
	cats.addDesc("21", catTVHD, "TV-Series HD")
	cats.addDesc("23", catTVSD, "TV-Series SD")
	cats.addDesc("13", catTVSport, "Sport")
	cats.addDesc("12", catAudioVideo, "Videoclips")
	cats.addDesc("7", catXXX, "XXX")

	d := &Definition{
		ID: "filelist", Name: "FileList.io", Description: "FileList (FL) is a ROMANIAN Private Torrent Tracker for 0DAY / GENERAL",
		Language: "ro-RO", Private: true, Links: []string{"https://filelist.io/", "https://thefl.org/"}, Upstream: "filelist",
		Caps:     Caps{Movie: true, TV: true, MovieImdb: true, TVImdb: true},
		required: []string{"username", "passkey"},
		Settings: []cardigann.SettingsField{
			{Name: "username", Type: "text", Label: "Username"},
			{Name: "passkey", Type: "password", Label: "Passkey"},
			{Name: "freeleechOnly", Type: "checkbox", Label: "Freeleech only", Default: "false"},
		},
	}
	d.search = func(ctx context.Context, ix *Indexer, q cardigann.Query) ([]model.Release, error) {
		rels, err := filelistSearch(ctx, ix, q, cats)
		return filterByQuery(rels, q), err
	}
	register(d)
}

// filelistURL is the address of a search (FileListRequestGenerator).
func filelistURL(ix *Indexer, cats catMap, q cardigann.Query) string {
	var p params
	set := func(k, v string) { p.add(k, v) }
	imdb := fullImdb(q.ImdbID)
	term := strings.TrimSpace(sanitize(q.Keywords))
	switch {
	case q.TV && (imdb != "" || strings.TrimSpace(q.Keywords) != ""):
		set("action", "search-torrents")
		if q.Season > 0 {
			set("season", strconv.Itoa(q.Season))
		}
		if q.Episode > 0 {
			set("episode", strconv.Itoa(q.Episode))
		}
		if imdb != "" {
			set("type", "imdb")
			set("query", imdb)
		} else {
			set("type", "name")
			set("query", term)
		}
	case !q.TV && imdb != "":
		set("action", "search-torrents")
		set("type", "imdb")
		set("query", imdb)
	case !q.TV && strings.TrimSpace(q.Keywords) != "":
		set("action", "search-torrents")
		set("type", "name")
		set("query", term)
	default:
		set("action", "latest-torrents")
	}
	if len(q.Categories) > 0 {
		set("category", strings.Join(cats.trackers(q.Categories), ","))
	}
	if ix.flag("freeleechOnly") {
		set("freeleech", "1")
	}
	return strings.TrimRight(ix.base(), "/") + "/api.php?" + p.encode()
}

func filelistSearch(ctx context.Context, ix *Indexer, q cardigann.Query, cats catMap) ([]model.Release, error) {
	// HttpIndexerBase.Fetch: a search by an id the site does not know is skipped
	if q.TvdbID > 0 || q.TmdbID > 0 {
		return nil, nil
	}
	// BasicNetworkCredential: the user name and the passkey
	auth := base64.StdEncoding.EncodeToString([]byte(ix.setting("username") + ":" + ix.setting("passkey")))
	resp, body, err := ix.do(ctx, http.MethodGet, filelistURL(ix, cats, q), nil, http.Header{
		"Accept":        {"application/json"},
		"Authorization": {"Basic " + auth},
	})
	if err != nil {
		return nil, err
	}
	return filelistParse(ix, resp, body, cats)
}

// filelistRow is a torrent of the API (FileListTorrent).
type filelistRow struct {
	ID            flexInt  `json:"id"`
	Name          string   `json:"name"`
	Size          flexInt  `json:"size"`
	Leechers      flexInt  `json:"leechers"`
	Seeders       flexInt  `json:"seeders"`
	TimesComplete flexInt  `json:"times_completed"`
	Files         flexInt  `json:"files"`
	Imdb          string   `json:"imdb"`
	FreeLeech     flexBool `json:"freeleech"`
	DoubleUp      flexBool `json:"doubleup"`
	UploadDate    string   `json:"upload_date"`
	Category      string   `json:"category"`
}

// bucharest is the zone of the dates of FileList (+02:00 in Prowlarr).
var bucharest = time.FixedZone("+0200", 2*3600)

// filelistParse reads an answer of the API (FileListParser.ParseResponse).
func filelistParse(ix *Indexer, resp *http.Response, body []byte, cats catMap) ([]model.Release, error) {
	if resp.StatusCode != http.StatusOK {
		return nil, i18n.Errorf("%s: HTTP answer %d", ix.Name, resp.StatusCode)
	}
	if strings.HasPrefix(string(body), `{"error"`) {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &e) == nil {
			return nil, i18n.Errorf("%s: the API answered with an error: %s", ix.Name, e.Error)
		}
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "application/json") {
		return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
	}
	var rows []filelistRow
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
	}
	freeOnly := ix.flag("freeleechOnly")
	var out []model.Release
	for _, row := range rows {
		if freeOnly && !bool(row.FreeLeech) {
			continue
		}
		id := strconv.FormatInt(int64(row.ID), 10)
		r := model.Release{
			GUID: "FileList-" + id, Title: row.Name, Size: int64(row.Size), Categories: cats.byDesc(row.Category),
			DownloadURL: ix.base() + "download.php?" + url.Values{"id": {id}, "passkey": {ix.setting("passkey")}}.Encode(),
			InfoURL:     ix.base() + "details.php?id=" + id,
			Seeders:     int(row.Seeders), Peers: int(row.Leechers + row.Seeders),
			Files: int(row.Files), Grabs: int(row.TimesComplete),
			DownloadVolumeFactor: 1, UploadVolumeFactor: 1, MinimumRatio: 1, MinimumSeedTime: 172800, // 48 hours
		}
		if row.FreeLeech {
			r.DownloadVolumeFactor = 0
		}
		if row.DoubleUp {
			r.UploadVolumeFactor = 2
		}
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", strings.TrimSpace(row.UploadDate), bucharest); err == nil {
			r.PublishDate = t.UTC()
		}
		if len(row.Imdb) > 2 {
			if n, err := strconv.Atoi(strings.TrimLeft(row.Imdb, "t")); err == nil && n > 0 {
				r.ImdbID = fmt.Sprintf("tt%07d", n)
			}
		}
		out = append(out, r)
	}
	return out, nil
}
