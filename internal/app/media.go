package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"cinearr/internal/backoff"
	"cinearr/internal/decision"
	"cinearr/internal/desktop"
	"cinearr/internal/i18n"
	"cinearr/internal/model"
	"cinearr/internal/parser"
	"cinearr/internal/player"
	"cinearr/internal/quality"
	"cinearr/internal/subtitles"
)

// Subtitles (Bazarr) and playback, for films and episodes.

// media is what the subtitles and the playback read of a film or an
// episode.
type media struct {
	ref       Ref
	file      *model.MovieFile
	subtitles []model.SubtitleFile
	hash      string          // download in progress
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
			md.hash = m.Download.Hash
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

// hashVideo sets the OpenSubtitles hash of the video, when it can be read.
func hashVideo(v *subtitles.Video) {
	if h, size, err := subtitles.Hash(v.Path); err == nil {
		v.Hash, v.Size = h, size
	}
}

// searchSubtitles queries every configured provider.
func (a *App) searchSubtitles(ctx context.Context, v subtitles.Video) ([]subtitles.Candidate, []string, error) {
	provs := a.SubtitleProviders()
	st := a.Store.Settings().Subtitles
	if len(provs) == 0 {
		return nil, nil, errors.New(SubtitleSetupProblem(st))
	}
	cs, errs := subtitles.SearchAll(ctx, provs, v, st.Languages, st.HearingImpaired)
	var msgs []string
	for _, e := range errs {
		msgs = append(msgs, e.Error())
	}
	if v.IsEpisode() && len(cs) == 0 && len(msgs) == 0 {
		series := false
		for _, p := range provs {
			if sc, ok := p.(interface{ SupportsEpisodes() bool }); ok && sc.SupportsEpisodes() {
				series = true
			}
		}
		if !series {
			msgs = append(msgs, i18n.T("None of your subtitle providers supports series: add Addic7ed (Gestdown), OpenSubtitles.com or another provider marked “Series” in Settings › Subtitles."))
		}
	}
	return cs, msgs, nil
}

// saveSubtitle downloads a candidate and writes it next to the video.
func (a *App) saveSubtitle(ctx context.Context, c subtitles.Candidate, v subtitles.Video) (model.SubtitleFile, error) {
	p := subtitles.Find(a.SubtitleProviders(), c.Provider)
	if p == nil {
		return model.SubtitleFile{}, i18n.Errorf("provider %q not configured", c.Provider)
	}
	if err := subtitles.Skipped(ctx, c.Provider); err != nil {
		return model.SubtitleFile{}, err
	}
	data, err := p.Download(ctx, subtitles.WithRef(c))
	if err != nil {
		subtitles.Failed(ctx, c.Provider, err)
		return model.SubtitleFile{}, err
	}
	sf, err := writeSubtitle(v, data, "", c.Language, c.HI, c.Forced, true)
	if err != nil {
		return sf, err
	}
	sf.Provider, sf.Score = c.Provider, c.Percent
	return sf, nil
}

// subtitleExts are the subtitle formats kept.
var subtitleExts = map[string]bool{".srt": true, ".ass": true, ".ssa": true, ".vtt": true, ".sub": true}

// writeSubtitle saves a subtitle (or the right one of a zip archive) as
// "<video>.<lang>[.hi|.forced].<ext>", converted to UTF-8 and checked.
// name is the original file name when known. With detect, the language
// read in the text replaces a different one given by the site (a site may
// label an English subtitle as French).
func writeSubtitle(v subtitles.Video, data []byte, name, lang string, hi, forced, detect bool) (model.SubtitleFile, error) {
	content, ext, err := subtitles.ExtractSubtitleFor(data, v.Season, v.Episode)
	if err != nil {
		return model.SubtitleFile{}, err
	}
	if e := strings.ToLower(filepath.Ext(name)); subtitleExts[e] {
		ext = e
	}
	if !subtitleExts[ext] {
		return model.SubtitleFile{}, i18n.New("not a subtitle file (.srt, .ass, .ssa, .vtt, .sub or a .zip containing one)")
	}
	// converted to UTF-8, then checked: a web page or a file without any
	// timed line is refused, and the extension follows the real format
	content = subtitles.ToUTF8(content)
	if ext, err = subtitles.Check(content, ext); err != nil {
		return model.SubtitleFile{}, err
	}
	if lang, err = subtitles.NormalizeLanguage(lang); err != nil {
		return model.SubtitleFile{}, err
	}
	if detect {
		if d := subtitles.Detect(content); d != "" && !subtitles.Close(d, lang) {
			lang = d
		}
	}
	path := subtitles.SavePath(v.Path, lang, hi, forced, ext)
	if filepath.Dir(path) != filepath.Dir(v.Path) {
		return model.SubtitleFile{}, i18n.Errorf("invalid subtitle file name: %s", filepath.Base(path))
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return model.SubtitleFile{}, err
	}
	return model.SubtitleFile{Path: path, Language: lang, HI: hi, Forced: forced}, nil
}

// ImportSubtitle adds a subtitle file chosen by the user (downloaded from
// any site) to a film or an episode.
func (a *App) ImportSubtitle(r Ref, data []byte, name, lang string) error {
	md, err := a.media(r)
	if err != nil {
		return err
	}
	v, err := md.videoFile()
	if err != nil {
		return err
	}
	sf, err := writeSubtitle(v, data, name, lang, false, false, false)
	if err != nil {
		return err
	}
	sf.Provider = "manual"
	a.setSubtitles(r, func(list []model.SubtitleFile) []model.SubtitleFile { return withSubtitle(list, sf) })
	a.mediaHistory(md, "subtitle", "%s subtitles added from a file (%s)", "%s %s: %s subtitles added from a file (%s)",
		strings.ToUpper(sf.Language), filepath.Base(name))
	return nil
}

// subtitleLang is the first wanted subtitle language.
func (a *App) subtitleLang() string {
	if l := a.Store.Settings().Subtitles.Languages; len(l) > 0 {
		return l[0]
	}
	return ""
}

// SubtitleLinks returns the search pages of the sites added by the user,
// for a film or an episode.
func (a *App) SubtitleLinks(r Ref) []subtitles.Link {
	md, err := a.media(r)
	if err != nil {
		return []subtitles.Link{}
	}
	p := md.links
	p.Lang = a.subtitleLang()
	return subtitles.Links(a.Store.Settings().Subtitles.Providers, p)
}

// withSubtitle adds sf to list, replacing a subtitle saved at the same path.
func withSubtitle(list []model.SubtitleFile, sf model.SubtitleFile) []model.SubtitleFile {
	out := make([]model.SubtitleFile, 0, len(list)+1)
	for _, s := range list {
		if s.Path != sf.Path {
			out = append(out, s)
		}
	}
	return append(out, sf)
}

// autoSubtitles downloads the best candidate for each wanted language still
// missing (Bazarr's "wanted" logic, score threshold included).
func (a *App) autoSubtitles(have []model.SubtitleFile, cands []subtitles.Candidate, save func(subtitles.Candidate) error) {
	st := a.Store.Settings().Subtitles
	got := map[string]bool{}
	for _, s := range have {
		if !s.Forced {
			got[s.Language] = true
		}
	}
	for _, lang := range st.Languages {
		lang = strings.ToLower(lang)
		if got[lang] {
			continue
		}
		for _, c := range cands {
			if c.Language != lang || c.Forced || c.Percent < st.MinPercent {
				continue
			}
			if err := save(c); err != nil {
				a.Log.Printf("subtitle download: %v", err)
				continue
			}
			break
		}
	}
}

// SearchSubtitles lists the subtitle candidates of a film or an episode.
func (a *App) SearchSubtitles(ctx context.Context, r Ref) ([]subtitles.Candidate, []string, error) {
	md, err := a.media(r)
	if err != nil {
		return nil, nil, err
	}
	v, err := md.videoFile()
	if err != nil {
		return nil, nil, err
	}
	return a.searchSubtitles(ctx, v)
}

// SyncMovieSubtitles reads again the subtitles next to the video of a film:
// files added by hand appear, files deleted by hand go. It reports whether
// the list changed. Called when the page of the film opens.
func (a *App) SyncMovieSubtitles(id int) bool {
	m, ok := a.Store.Movie(id)
	if !ok || m.File == nil {
		return false
	}
	subs, _ := sideSubtitles(m.File.Path, m.Subtitles)
	if sameSubtitles(subs, m.Subtitles) && m.File.TracksRead {
		return false
	}
	file := *m.File
	readTracks(&file)
	a.Store.UpdateMovie(id, func(x *model.Movie) {
		x.Subtitles = subs
		if x.File != nil && x.File.Path == file.Path {
			x.File.Embedded, x.File.TracksRead = file.Embedded, file.TracksRead
		}
	})
	return true
}

// SyncSeriesSubtitles does the same for every downloaded episode of a series.
func (a *App) SyncSeriesSubtitles(id int) bool {
	s, ok := a.Store.Series(id)
	if !ok {
		return false
	}
	type found struct {
		subs []model.SubtitleFile
		file model.MovieFile
	}
	updates := map[model.EpisodeKey]found{}
	for e := range s.AllEpisodes() {
		if e.File == nil {
			continue
		}
		subs, _ := sideSubtitles(e.File.Path, e.Subtitles)
		if sameSubtitles(subs, e.Subtitles) && e.File.TracksRead {
			continue
		}
		file := *e.File
		readTracks(&file)
		updates[model.EpisodeKey{Season: e.Season, Episode: e.Number}] = found{subs, file}
	}
	if len(updates) == 0 {
		return false
	}
	// one write for the whole series
	a.Store.UpdateSeries(id, func(x *model.Series) {
		for e := range x.AllEpisodes() {
			u, ok := updates[model.EpisodeKey{Season: e.Season, Episode: e.Number}]
			if !ok {
				continue
			}
			e.Subtitles = u.subs
			if e.File != nil && e.File.Path == u.file.Path {
				e.File.Embedded, e.File.TracksRead = u.file.Embedded, u.file.TracksRead
			}
		}
	})
	return true
}

func sameSubtitles(a, b []model.SubtitleFile) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Path != b[i].Path {
			return false
		}
	}
	return true
}

// DownloadSubtitle saves a candidate next to a film or an episode.
func (a *App) DownloadSubtitle(ctx context.Context, r Ref, c subtitles.Candidate) error {
	md, err := a.media(r)
	if err != nil {
		return err
	}
	v, err := md.videoFile()
	if err != nil {
		return err
	}
	sf, err := a.saveSubtitle(ctx, c, v)
	if err != nil {
		return err
	}
	a.setSubtitles(r, func(list []model.SubtitleFile) []model.SubtitleFile { return withSubtitle(list, sf) })
	a.mediaHistory(md, "subtitle", "%s subtitles downloaded (%s, %d %%)", "%s %s: %s subtitles downloaded (%s, %d %%)",
		strings.ToUpper(sf.Language), c.Provider, c.Percent)
	return nil
}

// AutoSubtitles fetches the missing subtitles of a film or an episode.
func (a *App) AutoSubtitles(ctx context.Context, r Ref) error {
	md, err := a.media(r)
	if err != nil || md.file == nil || len(a.SubtitleProviders()) == 0 {
		return err
	}
	// a film in its original version, when that version is in the user's
	// own language (the first subtitle language), needs no subtitles; the
	// subtitles for the deaf and hard of hearing are still wanted
	if st := a.Store.Settings().Subtitles; len(st.Languages) > 0 && !st.HearingImpaired &&
		originalInLanguage(md.file.Languages, md.original, st.Languages[0]) {
		a.mediaHistory(md, "subtitle", "Subtitles not downloaded: original version in your language (%s)",
			"%s %s: subtitles not downloaded, original version in your language (%s)", strings.ToUpper(st.Languages[0]))
		return nil
	}
	ctx = backoff.Automatic(ctx) // providers that keep failing are left alone
	cands, _, err := a.SearchSubtitles(ctx, r)
	if err != nil {
		return err
	}
	// a language already inside the video counts as present (Bazarr's
	// "use embedded subtitles")
	have := append([]model.SubtitleFile(nil), md.subtitles...)
	for _, e := range md.file.Embedded {
		have = append(have, model.SubtitleFile{Language: e.Language, Forced: e.Forced})
	}
	a.autoSubtitles(have, cands, func(c subtitles.Candidate) error { return a.DownloadSubtitle(ctx, r, c) })
	return nil
}

// originalInLanguage reports whether a video is in the original version of
// its film or series and that version is in lang, a subtitle language
// ("fr", "pt-br"). langs are the audio languages of its release
// (decision.EffectiveLanguages: "Original" for a MULTi or untagged release),
// original the ISO 639-1 code of TMDB. Only the original language counts,
// not a dubbing in lang: a MULTi release of a foreign film is watched in its
// original version. It is the idea of Bazarr's "exclude if matching audio".
func originalInLanguage(langs []string, original, lang string) bool {
	original = strings.ToLower(strings.TrimSpace(original))
	base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(lang)), "-")
	if original == "" || base != original {
		return false
	}
	name := decision.LanguageName(original)
	return slices.Contains(langs, "Original") || name != "" && slices.Contains(langs, name)
}

// ---------------------------------------------------------------------------
// Playback

// SubtitleChoice is the subtitle chosen before the launch: Set is false to
// keep the default (every subtitle file, the player picks by language);
// otherwise Index is a subtitle file of the film or episode, or -1 for
// none, and Track a subtitle track inside the video (from 1; 0 for none).
type SubtitleChoice struct {
	Set   bool
	Index int
	Track int
}

// ParseSubtitleChoice reads the "sub" parameter: empty for the default,
// "none", the index of a subtitle file, or "e" and the index of a track
// inside the video ("e0").
func ParseSubtitleChoice(v string) (SubtitleChoice, error) {
	switch v {
	case "":
		return SubtitleChoice{}, nil
	case "none":
		return SubtitleChoice{Set: true, Index: -1}, nil
	}
	if t, ok := strings.CutPrefix(v, "e"); ok {
		i, err := strconv.Atoi(t)
		if err != nil || i < 0 {
			return SubtitleChoice{}, i18n.New("subtitle not found")
		}
		return SubtitleChoice{Set: true, Index: -1, Track: i + 1}, nil
	}
	i, err := strconv.Atoi(v)
	if err != nil || i < 0 {
		return SubtitleChoice{}, i18n.New("subtitle not found")
	}
	return SubtitleChoice{Set: true, Index: i}, nil
}

// Play opens a film or an episode (or the file being downloaded) in the
// chosen player.
func (a *App) Play(r Ref, whileDownloading bool, choice SubtitleChoice, with string) error {
	md, err := a.media(r)
	if err != nil {
		return err
	}
	file, subs, tracks := "", []string(nil), 0
	switch {
	case md.file != nil && !whileDownloading:
		file, subs, tracks = md.file.Path, subtitlePaths(md.subtitles), len(md.file.Embedded)
	case md.hash != "":
		content, err := a.liveContent(md.hash)
		if err != nil {
			return err
		}
		if r.isSeries() {
			file = episodeFile(content, r.Season, r.Episode)
		} else {
			file = largestVideo(content)
		}
	}
	if err := a.launch(file, subs, tracks, md.player, choice, with); err != nil {
		return err
	}
	a.recordFor(r, "played", "Playing %s", md.name)
	return nil
}

// MediaFile is the path of the video of a film or an episode in the library.
func (a *App) MediaFile(r Ref) (string, error) {
	md, err := a.media(r)
	if err != nil {
		return "", err
	}
	if md.file == nil || md.file.Path == "" {
		return "", i18n.New("no file in the library")
	}
	return md.file.Path, nil
}

func subtitlePaths(subs []model.SubtitleFile) []string {
	out := make([]string, 0, len(subs))
	for _, s := range subs {
		out = append(out, s.Path)
	}
	return out
}

// liveContent returns the local path of a torrent being downloaded.
func (a *App) liveContent(hash string) (string, error) {
	dc := a.Downloader()
	ts, err := dc.Torrents(context.Background(), []string{hash})
	if err != nil || len(ts) == 0 {
		return "", i18n.Errorf("download not found in %s", dc.Name())
	}
	return a.mapPath(ts[0].ContentPath), nil
}

// PlayerError: the Cinearr player did not start; Other is an installed
// player to offer instead ("" when there is none).
type PlayerError struct{ Other string }

func (e *PlayerError) Error() string {
	if e.Other == "" {
		return i18n.T("The Cinearr player could not start. Install another player in Settings › Player.")
	}
	return i18n.T("The Cinearr player could not start.")
}

// launch starts the player with the settings (audio and subtitle
// languages, full screen, resume) and the subtitle chosen by the user, if
// any (it only applies to the subtitles of the library: not while
// downloading). with is a player to use instead of the one of the settings.
func (a *App) launch(file string, subs []string, tracks int, title string, choice SubtitleChoice, with string) error {
	if file == "" {
		return i18n.New("no file to play")
	}
	if _, err := os.Stat(file); err != nil {
		return i18n.Errorf("file not found: %s", file)
	}
	st := a.Store.Settings()
	kind, own := st.Player.Kind, st.Player.Path
	if with != "" {
		kind, own = with, ""
	}
	exe, err := player.Find(kind, own, a.Store.Dir())
	if err != nil {
		return err
	}
	o := player.Options{
		Title: title, Subtitles: subs, Fullscreen: st.Player.Fullscreen, AudioLang: st.Player.AudioLang,
		SubLang: strings.Join(st.Subtitles.Languages, ","), Resume: st.Player.Resume, DataDir: a.Store.Dir(), ExtraArgs: st.Player.ExtraArgs,
	}
	if choice.Set {
		if choice.Index >= len(subs) || choice.Track > tracks {
			return i18n.New("subtitle not found")
		}
		o.ChooseSubtitle, o.Track = true, choice.Track
		if choice.Index >= 0 {
			o.Subtitle = subs[choice.Index]
		}
	}
	cmd, err := player.Play(exe, file, o)
	if errors.Is(err, player.ErrNotStarted) {
		a.Log.Printf("[player] %v", err)
		return &PlayerError{Other: player.Other(a.Store.Dir())}
	}
	if err != nil {
		return err
	}
	// started by a click of the user: its window comes to the front
	desktop.BringToFront(cmd.Process.Pid)
	return nil
}

// videosIn lists the videos of a file or folder.
func videosIn(p string) []video {
	st, err := os.Stat(p)
	if err != nil {
		return nil
	}
	if !st.IsDir() {
		return []video{{p, st.Size()}}
	}
	var out []video
	_ = filepath.WalkDir(p, func(f string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !quality.IsMediaExtension(filepath.Ext(f)) {
			return nil
		}
		if fi, err := d.Info(); err == nil {
			out = append(out, video{f, fi.Size()})
		}
		return nil
	})
	return out
}

// largestVideo returns the main video of a download.
func largestVideo(p string) string {
	best := video{}
	for _, v := range videosIn(p) {
		if v.size > best.size {
			best = v
		}
	}
	return best.path
}

// episodeFile finds the video of one episode in a download (the largest
// video when no file is named after the episode).
func episodeFile(p string, season, number int) string {
	for _, v := range videosIn(p) {
		if pe := parser.ParseEpisodeTitle(filepath.Base(v.path)); pe != nil && pe.Covers(season, number) && !pe.FullSeason {
			return v.path
		}
	}
	return largestVideo(p)
}
