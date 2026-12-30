// Package model holds the types shared by the services.
package model

import (
	"cmp"
	"iter"
	"slices"
	"strings"
	"time"
)

// Release is a search result returned by an indexer (ReleaseInfo/TorrentInfo).
type Release struct {
	GUID                 string    `json:"guid"`
	Title                string    `json:"title"`
	Indexer              string    `json:"indexer"`
	IndexerID            string    `json:"indexerId"`
	DownloadURL          string    `json:"downloadUrl,omitempty"`
	MagnetURL            string    `json:"magnetUrl,omitempty"`
	InfoHash             string    `json:"infoHash,omitempty"`
	InfoURL              string    `json:"infoUrl,omitempty"`
	Size                 int64     `json:"size"`
	Seeders              int       `json:"seeders"`
	Peers                int       `json:"peers"`
	Grabs                int       `json:"grabs"`
	Files                int       `json:"files,omitempty"`
	PublishDate          time.Time `json:"publishDate"`
	Categories           []int     `json:"categories,omitempty"`
	ImdbID               string    `json:"imdbId,omitempty"`
	TmdbID               int       `json:"tmdbId,omitempty"`
	DownloadVolumeFactor float64   `json:"downloadVolumeFactor"`
	UploadVolumeFactor   float64   `json:"uploadVolumeFactor"`
	MinimumRatio         float64   `json:"minimumRatio,omitempty"`
	MinimumSeedTime      int64     `json:"minimumSeedTime,omitempty"`
	Private              bool      `json:"private"`
	IndexerPriority      int       `json:"indexerPriority"`
}

// MovieStatus values.
const (
	StatusWanted      = "wanted"
	StatusDownloading = "downloading"
	StatusImporting   = "importing"
	StatusAvailable   = "available"
	StatusFailed      = "failed"
)

// Movie is a film added to the library.
type Movie struct {
	TmdbID            int       `json:"tmdbId"`
	ImdbID            string    `json:"imdbId,omitempty"`
	Title             string    `json:"title"`
	OriginalTitle     string    `json:"originalTitle,omitempty"`
	EnglishTitle      string    `json:"englishTitle,omitempty"`
	OriginalLanguage  string    `json:"originalLanguage,omitempty"`
	AlternativeTitles []string  `json:"alternativeTitles,omitempty"`
	Year              int       `json:"year"`
	Runtime           int       `json:"runtime"`
	Overview          string    `json:"overview,omitempty"`
	PosterPath        string    `json:"posterPath,omitempty"`
	BackdropPath      string    `json:"backdropPath,omitempty"`
	Genres            []string  `json:"genres,omitempty"`
	Countries         []string  `json:"countries,omitempty"` // of origin, ISO 3166-1
	Rating            float64   `json:"rating,omitempty"`
	Status            string    `json:"status"`
	StatusMessage     string    `json:"statusMessage,omitempty"`
	Added             time.Time `json:"added"`
	// FoundByScan: the film was added by the reading of the films folder
	// (a file there), not by the user nor by a list.
	FoundByScan bool           `json:"foundByScan,omitempty"`
	File        *MovieFile     `json:"file,omitempty"`
	Download    *Download      `json:"download,omitempty"`
	Subtitles   []SubtitleFile `json:"subtitles,omitempty"`
	Viewing
}

// Viewing is what is known of the viewing of a film or an episode. It is
// only shown: nothing is deleted, downloaded nor stopped because of it.
type Viewing struct {
	// Watched is when the film was marked as watched, zero when it is not.
	Watched time.Time `json:"watched,omitzero"`
	// Played is the time really played in the Cinearr player so far, in
	// seconds, while the film is not watched.
	Played int `json:"played,omitempty"`
}

// SetWatched marks a film or an episode; the first date is kept.
func (v *Viewing) SetWatched(on bool) {
	switch {
	case !on:
		*v = Viewing{}
	case v.Watched.IsZero():
		*v = Viewing{Watched: time.Now()}
	}
}

// MovieFile is the imported video file.
type MovieFile struct {
	Path         string    `json:"path"`
	Size         int64     `json:"size"`
	QualityID    int       `json:"qualityId"`
	QualityName  string    `json:"qualityName"`
	ReleaseTitle string    `json:"releaseTitle"`
	ReleaseGroup string    `json:"releaseGroup,omitempty"`
	Languages    []string  `json:"languages,omitempty"`
	Imported     time.Time `json:"imported"`
	TorrentHash  string    `json:"torrentHash,omitempty"` // still seeding in qBittorrent
	Archived     bool      `json:"archived,omitempty"`    // the torrent holds it in RAR archives
	// Embedded are the subtitle tracks inside the video; TracksRead tells
	// that the video was read (it may have none).
	Embedded   []EmbeddedSubtitle `json:"embedded,omitempty"`
	TracksRead bool               `json:"tracksRead,omitempty"`
	// HDR are the formats of HDR of its image (quality.HDR10…), Dolby Vision
	// first; HDRRead tells that the video was read (it may have none).
	HDR     []string `json:"hdr,omitempty"`
	HDRRead bool     `json:"hdrRead,omitempty"`
}

// EmbeddedSubtitle is a subtitle track inside a video file.
type EmbeddedSubtitle struct {
	Index    int    `json:"index"`    // among the subtitle tracks of the file, from 0
	Language string `json:"language"` // code as for the subtitle files ("fr", "pt-br"), "und" if unknown
	Name     string `json:"name,omitempty"`
	Codec    string `json:"codec,omitempty"`
	HI       bool   `json:"hi,omitempty"`
	Forced   bool   `json:"forced,omitempty"`
	// Delay is the one set in the Cinearr player.
	Delay SubtitleDelay `json:"delay,omitzero"`
}

// Download tracks a release sent to the torrent client.
type Download struct {
	Hash         string    `json:"hash"`
	ReleaseTitle string    `json:"releaseTitle"`
	Indexer      string    `json:"indexer"`
	QualityID    int       `json:"qualityId"`
	QualityName  string    `json:"qualityName"`
	Size         int64     `json:"size"`
	Added        time.Time `json:"added"`
	Progress     float64   `json:"progress"`
	State        string    `json:"state"`
	ETA          int64     `json:"eta"`
	DlSpeed      int64     `json:"dlSpeed"`
	Seeds        int       `json:"seeds"` // connected
	// Absent when the client does not tell them: the connected peers that
	// are not seeds, the seeds and the other peers the trackers announce,
	// the upload rate and the upload ratio.
	Peers      *int     `json:"peers,omitempty"`
	SwarmSeeds *int     `json:"swarmSeeds,omitempty"`
	SwarmPeers *int     `json:"swarmPeers,omitempty"`
	UpSpeed    *int64   `json:"upSpeed,omitempty"`
	Uploaded   *int64   `json:"uploaded,omitempty"` // in all
	Ratio      *float64 `json:"ratio,omitempty"`
	Checked    bool     `json:"checked"` // file list verified for dangerous content
	// Archived: its videos are in RAR archives, read and extracted (Extracting)
	// by the import; nothing can be played before.
	Archived   bool `json:"archived,omitempty"`
	Extracting bool `json:"extracting,omitempty"`
	// Placing are the videos that its import puts in the library, noted
	// before: an import that is interrupted is finished from there.
	Placing []Placement `json:"placing,omitempty"`
}

// Still is the download without what changes all the time while it runs: the library is
// not written for these numbers.
func (d Download) Still() Download {
	d.Progress, d.ETA, d.DlSpeed, d.Seeds = 0, 0, 0, 0
	d.Peers, d.SwarmSeeds, d.SwarmPeers, d.UpSpeed, d.Uploaded, d.Ratio = nil, nil, nil, nil, nil, nil
	return d
}

// Placement is a video of a download and its place in the library.
type Placement struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Size    int64  `json:"size"`
	Archive string `json:"archive,omitempty"` // that From is in: it never leaves it
}

// SubtitleFile is a subtitle saved next to the movie file.
type SubtitleFile struct {
	Path     string `json:"path"`
	Language string `json:"language"`
	Provider string `json:"provider"`
	Score    int    `json:"score"`
	HI       bool   `json:"hi,omitempty"`
	Forced   bool   `json:"forced,omitempty"`
	// Delay is the one set in the Cinearr player.
	Delay SubtitleDelay `json:"delay,omitzero"`
}

// SubtitleDelay is the delay the user set on a subtitle in the Cinearr
// player, for a text that comes before or after the sound.
type SubtitleDelay struct {
	Seconds float64 `json:"seconds"` // shown later when positive
	// Of tells what it was set on (app.delayMark): the delay is forgotten
	// once the video or the subtitle is replaced.
	Of string `json:"of"`
}

// ListState is what Cinearr keeps of an import list between two syncs.
type ListState struct {
	LastSync time.Time `json:"lastSync,omitempty"`
	Error    string    `json:"error,omitempty"`
	Items    int       `json:"items"` // titles in the list at the last sync
	Added    int       `json:"added"` // titles added at the last sync
	// NotFound are titles of the last sync that TMDB does not know.
	NotFound []string `json:"notFound,omitempty"`
	// Seen are the titles already handled ("movie:27205", "tv:1920"):
	// added, or already in the library. A title deleted from the library
	// is not added again (Radarr's list exclusions).
	Seen []string `json:"seen,omitempty"`
	// Memo keeps the TMDB ids found for the titles of the list
	// ("letterboxd:inception" → "movie:27205").
	Memo map[string]string `json:"memo,omitempty"`
}

// BlocklistEntry prevents a release from being grabbed again.
type BlocklistEntry struct {
	TmdbID   int       `json:"tmdbId"`
	SeriesID int       `json:"seriesId,omitempty"` // TMDB id of the series (TmdbID is then 0)
	Title    string    `json:"title"`
	Hash     string    `json:"hash,omitempty"`
	Indexer  string    `json:"indexer,omitempty"`
	Reason   string    `json:"reason"`
	Date     time.Time `json:"date"`
}

// HistoryEvent is an entry of the activity log.
type HistoryEvent struct {
	Date     time.Time `json:"date"`
	TmdbID   int       `json:"tmdbId,omitempty"`
	SeriesID int       `json:"seriesId,omitempty"`
	Kind     string    `json:"kind"` // grabbed, imported, failed, subtitle, deleted, warning
	Message  string    `json:"message"`
}

// Series is a TV series added to the library (Sonarr's Series).
type Series struct {
	TmdbID            int              `json:"tmdbId"`
	TvdbID            int              `json:"tvdbId,omitempty"`
	ImdbID            string           `json:"imdbId,omitempty"`
	Title             string           `json:"title"`
	OriginalTitle     string           `json:"originalTitle,omitempty"`
	EnglishTitle      string           `json:"englishTitle,omitempty"`
	OriginalLanguage  string           `json:"originalLanguage,omitempty"`
	AlternativeTitles []string         `json:"alternativeTitles,omitempty"`
	RomajiTitle       string           `json:"romajiTitle,omitempty"` // of an anime: its Japanese title in Latin letters
	Year              int              `json:"year"`
	Runtime           int              `json:"runtime"` // typical episode length (minutes)
	Overview          string           `json:"overview,omitempty"`
	PosterPath        string           `json:"posterPath,omitempty"`
	BackdropPath      string           `json:"backdropPath,omitempty"`
	Genres            []string         `json:"genres,omitempty"`    // in the language of the interface
	GenreIDs          []int            `json:"genreIds,omitempty"`  // of TMDB
	Countries         []string         `json:"countries,omitempty"` // of origin, ISO 3166-1
	Rating            float64          `json:"rating,omitempty"`
	Network           string           `json:"network,omitempty"`
	State             string           `json:"state,omitempty"` // TMDB status: Returning Series, Ended…
	Added             time.Time        `json:"added"`
	Refreshed         time.Time        `json:"refreshed"`
	Seasons           []Season         `json:"seasons"`
	Downloads         []SeriesDownload `json:"downloads"`
}

// Season of a series.
type Season struct {
	Number     int       `json:"number"`
	Name       string    `json:"name,omitempty"`
	Overview   string    `json:"overview,omitempty"`
	PosterPath string    `json:"posterPath,omitempty"`
	AirDate    string    `json:"airDate,omitempty"`
	Episodes   []Episode `json:"episodes"`
}

// Episode of a season. Status is "" while nothing was asked for it, then
// wanted, downloading, importing, available or failed.
type Episode struct {
	Season        int            `json:"season"`
	Number        int            `json:"number"`
	Title         string         `json:"title"`
	Overview      string         `json:"overview,omitempty"`
	AirDate       string         `json:"airDate,omitempty"`
	Runtime       int            `json:"runtime,omitempty"`
	Status        string         `json:"status,omitempty"`
	StatusMessage string         `json:"statusMessage,omitempty"`
	DownloadHash  string         `json:"downloadHash,omitempty"`
	File          *MovieFile     `json:"file,omitempty"`
	Subtitles     []SubtitleFile `json:"subtitles,omitempty"`
	Viewing
}

// Aired reports whether the episode has been broadcast (air date today or
// earlier).
func (e Episode) Aired(now time.Time) bool {
	if len(e.AirDate) < 10 {
		return false
	}
	d, err := time.Parse("2006-01-02", e.AirDate[:10])
	return err == nil && !d.After(now)
}

// EpisodeKey identifies an episode.
type EpisodeKey struct {
	Season  int `json:"season"`
	Episode int `json:"episode"`
}

// SeriesDownload is a release sent to the torrent client for one or more
// episodes (a season pack covers a whole season).
type SeriesDownload struct {
	Download
	Episodes  []EpisodeKey `json:"episodes"`
	Label     string       `json:"label"` // S02E01, S02E01-E03, S02…
	Importing bool         `json:"importing,omitempty"`
}

// CompareEpisodes orders episodes by season, then by number.
func CompareEpisodes(a, b EpisodeKey) int {
	return cmp.Or(cmp.Compare(a.Season, b.Season), cmp.Compare(a.Episode, b.Episode))
}

// AllEpisodes iterates over every episode of the series, season after
// season; the pointers let the loop change them.
func (s *Series) AllEpisodes() iter.Seq[*Episode] {
	return func(yield func(*Episode) bool) {
		for i := range s.Seasons {
			for j := range s.Seasons[i].Episodes {
				if !yield(&s.Seasons[i].Episodes[j]) {
					return
				}
			}
		}
	}
}

// Genres of TMDB whose episodes are often named by their number since the
// first one, without a season.
const (
	genreAnimation = 16
	genreSoap      = 10766
)

// Anime reports whether the series is a Japanese animation.
func (s *Series) Anime() bool {
	return slices.Contains(s.GenreIDs, genreAnimation) && (s.OriginalLanguage == "ja" || slices.Contains(s.Countries, "JP"))
}

// Numbered reports whether the releases of the series may give the number
// of the episode since the first one ("Title 2031") rather than its season:
// the animes and the soaps.
func (s *Series) Numbered() bool { return s.Anime() || slices.Contains(s.GenreIDs, genreSoap) }

// EpisodeNumber is the number of an episode since the first one of the
// series: the episodes of the seasons before it, then its own number. A
// season whose numbers follow those of the season before is not counted
// twice. It is 0 for a special and an unknown episode.
func (s *Series) EpisodeNumber(k EpisodeKey) int {
	if k.Season <= 0 || s.Episode(k.Season, k.Episode) == nil {
		return 0
	}
	// before: what is added to the numbers of a season; total and last: the
	// last episode of the season before, since the first one and in its season
	before, total, last := 0, 0, 0
	for _, se := range s.Seasons { // in order, as their episodes
		if se.Number <= 0 || len(se.Episodes) == 0 {
			continue
		}
		first, end := se.Episodes[0].Number, se.Episodes[len(se.Episodes)-1].Number
		switch {
		case first > total: // the numbers already count the seasons before
			before = 0
		case first <= last: // they start again
			before = total
		}
		if se.Number == k.Season {
			return before + k.Episode
		}
		total, last = before+end, end
	}
	return 0
}

// Episode returns a pointer to an episode of the series, or nil.
func (s *Series) Episode(season, number int) *Episode {
	for i := range s.Seasons {
		if s.Seasons[i].Number != season {
			continue
		}
		for j := range s.Seasons[i].Episodes {
			if s.Seasons[i].Episodes[j].Number == number {
				return &s.Seasons[i].Episodes[j]
			}
		}
	}
	return nil
}

// SeasonByNumber returns a pointer to a season, or nil.
func (s *Series) SeasonByNumber(n int) *Season {
	for i := range s.Seasons {
		if s.Seasons[i].Number == n {
			return &s.Seasons[i]
		}
	}
	return nil
}

// DownloadByHash returns a pointer to a download of the series, or nil.
func (s *Series) DownloadByHash(hash string) *SeriesDownload {
	for i := range s.Downloads {
		if strings.EqualFold(s.Downloads[i].Hash, hash) {
			return &s.Downloads[i]
		}
	}
	return nil
}
