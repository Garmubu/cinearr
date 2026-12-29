package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"cinearr/internal/backoff"
	"cinearr/internal/decision"
	"cinearr/internal/i18n"
	"cinearr/internal/model"
	"cinearr/internal/subtitles"
)

// Subtitles of a film or an episode: search, automatic choice, files found or
// added by hand.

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
	sf, err := a.writeSubtitle(v, data, "", c.Language, c.HI, c.Forced, true)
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
func (a *App) writeSubtitle(v subtitles.Video, data []byte, name, lang string, hi, forced, detect bool) (model.SubtitleFile, error) {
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
	defer a.mine(path)()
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
	sf, err := a.writeSubtitle(v, data, name, lang, false, false, false)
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
	found, changed := rereadSubtitles(*m.File, m.Subtitles)
	if changed {
		a.Store.UpdateMovie(id, func(x *model.Movie) { x.Subtitles = found.apply(x.File) })
	}
	return changed
}

// foundSubtitles are the subtitles read again of a video: the files next to
// it, and the tracks inside it.
type foundSubtitles struct {
	files []model.SubtitleFile
	video model.MovieFile
}

// rereadSubtitles reads again the subtitles of a video, and tells whether
// they changed since old.
func rereadSubtitles(video model.MovieFile, old []model.SubtitleFile) (foundSubtitles, bool) {
	files, _ := sideSubtitles(video.Path, old)
	if !forgetDelays(&video, files) && sameSubtitles(files, old) && video.TracksRead {
		return foundSubtitles{}, false
	}
	readTracks(&video)
	return foundSubtitles{files, video}, true
}

// apply gives the tracks to the file f, when it is still the same video, and
// returns the subtitle files.
func (s foundSubtitles) apply(f *model.MovieFile) []model.SubtitleFile {
	if f != nil && f.Path == s.video.Path {
		f.Embedded, f.TracksRead = s.video.Embedded, s.video.TracksRead
	}
	return s.files
}

// SyncSeriesSubtitles does the same for every downloaded episode of a series.
func (a *App) SyncSeriesSubtitles(id int) bool {
	s, ok := a.Store.Series(id)
	if !ok {
		return false
	}
	updates := map[model.EpisodeKey]foundSubtitles{}
	for e := range s.AllEpisodes() {
		if e.File == nil {
			continue
		}
		if found, changed := rereadSubtitles(*e.File, e.Subtitles); changed {
			updates[model.EpisodeKey{Season: e.Season, Episode: e.Number}] = found
		}
	}
	if len(updates) == 0 {
		return false
	}
	// one write for the whole series
	a.Store.UpdateSeries(id, func(x *model.Series) {
		for e := range x.AllEpisodes() {
			if u, ok := updates[model.EpisodeKey{Season: e.Season, Episode: e.Number}]; ok {
				e.Subtitles = u.apply(e.File)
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
	_, err := a.downloadSubtitle(ctx, r, c)
	return err
}

func (a *App) downloadSubtitle(ctx context.Context, r Ref, c subtitles.Candidate) (model.SubtitleFile, error) {
	md, err := a.media(r)
	if err != nil {
		return model.SubtitleFile{}, err
	}
	v, err := md.videoFile()
	if err != nil {
		return model.SubtitleFile{}, err
	}
	sf, err := a.saveSubtitle(ctx, c, v)
	if err != nil {
		return sf, err
	}
	a.setSubtitles(r, func(list []model.SubtitleFile) []model.SubtitleFile { return withSubtitle(list, sf) })
	a.mediaHistory(md, "subtitle", "%s subtitles downloaded (%s, %d %%)", "%s %s: %s subtitles downloaded (%s, %d %%)",
		strings.ToUpper(sf.Language), c.Provider, c.Percent)
	return sf, nil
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
