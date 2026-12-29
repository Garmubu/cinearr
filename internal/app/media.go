package app

import (
	"fmt"
	"path/filepath"

	"cinearr/internal/i18n"
	"cinearr/internal/model"
	"cinearr/internal/parser"
	"cinearr/internal/subtitles"
)

// What the subtitles (subtitles.go) and the playback (playback.go) share, for
// films and episodes.

// media is what the subtitles and the playback read of a film or an
// episode.
type media struct {
	ref       Ref
	file      *model.MovieFile
	subtitles []model.SubtitleFile
	hash      string          // download in progress
	checked   bool            // the list of its files was checked
	archived  bool            // its videos are in archives
	video     subtitles.Video // the title, for the providers (no file yet)
	links     subtitles.LinkParams
	player    string // window title of the player
	name      string // the film or the episode in the history
	series    string // title of the series of an episode
	label     string // S01E02, for an episode
	original  string // original language of the film or series (TMDB, ISO 639-1)
}

// media reads a film or an episode of the library.
func (a *App) media(r Ref) (media, error) {
	if !r.isSeries() {
		m, ok := a.Store.Movie(r.Movie)
		if !ok {
			return media{}, i18n.New("film not found")
		}
		md := media{ref: r, file: m.File, subtitles: m.Subtitles, name: m.Title, player: fmt.Sprintf("%s (%d)", m.Title, m.Year), original: m.OriginalLanguage,
			video: subtitles.Video{ImdbID: m.ImdbID, TmdbID: m.TmdbID, Title: m.Title, Year: m.Year, AltTitles: []string{m.Title, m.EnglishTitle}},
			links: subtitles.LinkParams{Title: m.Title, Original: m.OriginalTitle, Query: fmt.Sprintf("%s %d", m.Title, m.Year), Year: m.Year,
				ImdbID: m.ImdbID, TmdbID: m.TmdbID}}
		if m.OriginalTitle != "" {
			md.video.Title = m.OriginalTitle
		}
		if m.Download != nil {
			md.hash, md.checked, md.archived = m.Download.Hash, m.Download.Checked, m.Download.Archived
		}
		return md, nil
	}
	s, ok := a.Store.Series(r.Series)
	if !ok {
		return media{}, i18n.New("series not found")
	}
	e := s.Episode(r.Season, r.Episode)
	if e == nil {
		return media{}, i18n.New("episode not found")
	}
	label := episodeLabel([]model.EpisodeKey{{Season: e.Season, Episode: e.Number}})
	md := media{ref: r, file: e.File, subtitles: e.Subtitles, hash: e.DownloadHash, series: s.Title, label: label,
		name: s.Title + " " + label, player: s.Title + " - " + label, original: s.OriginalLanguage,
		video: subtitles.Video{ImdbID: s.ImdbID, TmdbID: s.TmdbID, Title: s.Title, Year: s.Year, AltTitles: []string{s.Title, s.EnglishTitle},
			Season: e.Season, Episode: e.Number, TvdbID: s.TvdbID},
		links: subtitles.LinkParams{Title: s.Title, Original: s.OriginalTitle, Query: fmt.Sprintf("%s S%02dE%02d", s.Title, e.Season, e.Number),
			Year: s.Year, ImdbID: s.ImdbID, TmdbID: s.TmdbID, TvdbID: s.TvdbID, Season: e.Season, Episode: e.Number}}
	if d := s.DownloadByHash(e.DownloadHash); d != nil {
		md.checked, md.archived = d.Checked, d.Archived
	}
	if e.Title != "" {
		md.player += " - " + e.Title
	}
	if s.OriginalTitle != "" {
		md.video.Title = s.OriginalTitle
	}
	return md, nil
}

// videoFile returns the video of the file of md, for the subtitle
// providers.
func (md media) videoFile() (subtitles.Video, error) {
	if md.file == nil {
		if md.ref.isSeries() {
			return subtitles.Video{}, i18n.New("the episode has no file yet")
		}
		return subtitles.Video{}, i18n.New("the film has no file yet")
	}
	v := md.video
	v.Path, v.ReleaseName = md.file.Path, md.file.ReleaseTitle
	if md.ref.isSeries() {
		// the release of a season pack does not name the episode: the file does
		if pe := parser.ParseEpisodeTitle(v.ReleaseName); pe == nil || len(pe.Episodes) == 0 {
			v.ReleaseName = filepath.Base(v.Path)
		}
	} else if v.ReleaseName == "" {
		v.ReleaseName = filepath.Base(v.Path)
	}
	hashVideo(&v)
	return v, nil
}

// mediaHistory records an event of a film (filmFormat) or of an episode
// (episodeFormat, which starts with the series and the episode).
func (a *App) mediaHistory(md media, kind, filmFormat, episodeFormat string, args ...any) {
	if md.ref.isSeries() {
		a.recordFor(md.ref, kind, episodeFormat, append([]any{md.series, md.label}, args...)...)
		return
	}
	a.recordFor(md.ref, kind, filmFormat, args...)
}

// setSubtitles changes the subtitles of a film or an episode.
func (a *App) setSubtitles(r Ref, fn func([]model.SubtitleFile) []model.SubtitleFile) {
	if !r.isSeries() {
		a.Store.UpdateMovie(r.Movie, func(m *model.Movie) { m.Subtitles = fn(m.Subtitles) })
		return
	}
	a.Store.UpdateSeries(r.Series, func(x *model.Series) {
		if e := x.Episode(r.Season, r.Episode); e != nil {
			e.Subtitles = fn(e.Subtitles)
		}
	})
}
