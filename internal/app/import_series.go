package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"cinearr/internal/decision"
	"cinearr/internal/dlclient"
	"cinearr/internal/i18n"
	"cinearr/internal/model"
	"cinearr/internal/parser"
	"cinearr/internal/quality"
)

// Import of a finished download of a series (see importer.go).

// leadingNumber reads "05 - Title.mkv" in season packs whose files carry no
// SxxEyy.
var leadingNumber = regexp.MustCompile(`^(?:E|Ep|Episode)?[ ._-]?(\d{1,3})(?:[ ._-]|$)`)

// mapEpisodeFiles assigns the videos of a download of the series s to the
// episodes it was grabbed for.
func mapEpisodeFiles(videos []video, s model.Series, d model.SeriesDownload) map[model.EpisodeKey]string {
	out := map[model.EpisodeKey]string{}
	wanted := map[model.EpisodeKey]bool{}
	seasons := map[int]bool{}
	for _, k := range d.Episodes {
		wanted[k] = true
		seasons[k.Season] = true
	}
	for _, v := range videos {
		numbered := false
		for _, name := range numberedNames(v.path, v.archive) {
			pe := decision.ReadEpisode(name, s, single(d.Episodes))
			if pe == nil || len(pe.Episodes) == 0 {
				continue
			}
			for _, e := range pe.Episodes {
				if k := (model.EpisodeKey{Season: pe.Season, Episode: e}); wanted[k] {
					out[k] = v.path
				}
			}
			numbered = true
			break
		}
		if numbered || len(seasons) != 1 {
			continue
		}
		if m := leadingNumber.FindStringSubmatch(parser.RemoveFileExtension(filepath.Base(v.path))); m != nil {
			n, _ := strconv.Atoi(m[1])
			for s := range seasons {
				if k := (model.EpisodeKey{Season: s, Episode: n}); wanted[k] {
					out[k] = v.path
				}
			}
		}
	}
	// a single-episode release with one unnamed video
	if rel := decision.ReadEpisode(d.ReleaseTitle, s, single(d.Episodes)); len(out) == 0 && len(videos) == 1 && len(d.Episodes) == 1 && (rel == nil || !rel.FullSeason) {
		out[d.Episodes[0]] = videos[0].path
	}
	return out
}

// importSeriesDownload hardlinks (copies / moves) the episodes into
// "<series folder>/Title (Year)/Season 02/".
func (a *App) importSeriesDownload(ctx context.Context, id int, hash string, t dlclient.Torrent) {
	s, ok := a.Store.Series(id)
	if !ok || s.DownloadByHash(hash) == nil {
		return
	}
	dl := *s.DownloadByHash(hash)
	st := a.Store.Settings()
	fail := func(msg string, block bool) {
		if _, ok := a.download(SeriesRef(id), hash); !ok {
			return // cancelled meanwhile
		}
		if block {
			_ = a.Downloader().Remove(ctx, t.Hash, true)
			a.failDownload(SeriesRef(id), dl.Download, dl.Episodes, msg, true)
			return
		}
		a.Store.UpdateSeries(id, func(x *model.Series) {
			if d := x.DownloadByHash(hash); d != nil {
				d.Importing = false
			}
			for _, k := range dl.Episodes {
				if e := x.Episode(k.Season, k.Episode); e != nil && strings.EqualFold(e.DownloadHash, hash) {
					e.Status = model.StatusFailed
					e.StatusMessage = i18n.Tf("Import failed: %s", msg)
				}
			}
		})
		a.seriesHistory(id, "failed", "Import of %s failed: %s", s.Title+" "+dl.Label, msg)
	}
	if st.SeriesPath == "" {
		fail(i18n.T("series folder not configured (Settings › Library)"), false)
		return
	}
	content, files, videos, problem, bad := a.readDownload(ctx, dl.Download, t, 150<<20)
	if problem != "" {
		fail(problem, bad)
		return
	}
	mapped := mapEpisodeFiles(videos, s, dl)
	if len(mapped) == 0 {
		fail(i18n.T("no file matches the selected episodes"), true)
		return
	}

	relQ := parser.ParseQuality(dl.ReleaseTitle).Quality
	langs, group := []string{}, ""
	if pe := decision.ReadEpisode(dl.ReleaseTitle, s, single(dl.Episodes)); pe != nil {
		langs = decision.EffectiveLanguages(dl.ReleaseTitle, pe.Languages, st.Profile, s.OriginalLanguage)
		group = pe.ReleaseGroup
	}
	seriesDir := filepath.Join(st.SeriesPath, cleanFileName(fmt.Sprintf("%s (%d)", s.Title, s.Year)))

	// a file holding several episodes (S02E01E02) is imported once
	byFile := map[string][]model.EpisodeKey{}
	for k, v := range mapped {
		byFile[v] = append(byFile[v], k)
	}
	byPath := map[string]video{}
	for _, v := range videos {
		byPath[v.path] = v
	}
	files, packed := withPackedSubtitles(files, videos)
	type done struct {
		file model.MovieFile
		subs []model.SubtitleFile
	}
	results := map[model.EpisodeKey]done{}
	var errs []string
	refused := map[model.EpisodeKey]string{} // why the system kept an episode out of the library
	moved, extracted := false, false
	for _, src := range slices.Sorted(maps.Keys(byFile)) {
		keys := byFile[src]
		slices.SortFunc(keys, model.CompareEpisodes)
		first := s.Episode(keys[0].Season, keys[0].Episode)
		if first == nil {
			continue
		}
		q := relQ
		if q.ID == quality.Unknown.ID {
			q = parser.ParseQuality(filepath.Base(src)).Quality
		}
		// an existing better file is kept
		if first.File != nil && slices.Index(st.Profile.Allowed, first.File.QualityID) > slices.Index(st.Profile.Allowed, q.ID) {
			continue
		}
		name := fmt.Sprintf("%s - %s", s.Title, episodeLabel(keys))
		if first.Title != "" && len(keys) == 1 {
			name += " - " + first.Title
		}
		name = cleanFileName(name)
		if q.ID != quality.Unknown.ID {
			name += " [" + q.Name + "]"
		}
		dest := filepath.Join(seriesDir, seasonFolder(keys[0].Season), name+quality.Extension(filepath.Base(src)))
		v := byPath[src]
		defer a.mine(dest)() // until the end of the import: its subtitles come with it
		seed, err := a.place(SeriesRef(id), t.Hash, v, dest, first.File)
		if err != nil {
			errs = append(errs, a.reason(err))
			if d := new(denied); errors.As(err, &d) {
				for _, k := range keys {
					refused[k] = i18n.Tf("Import failed: %s", d.once)
				}
			}
			continue
		}
		moved, extracted = moved || seed == "", extracted || v.archive != ""
		f := model.MovieFile{Path: dest, Size: v.size, QualityID: q.ID, QualityName: q.Name, ReleaseTitle: dl.ReleaseTitle,
			ReleaseGroup: group, Languages: langs, Imported: time.Now(), TorrentHash: seed, Archived: v.archive != ""}
		readTracks(&f) // the subtitles inside the video
		readHDR(&f)
		subs := a.replaceFile(first.File, dest, first.Subtitles)
		subs = importReleaseSubtitles(releaseSubtitles(content, files, packed, src, keys[0].Season, keys[0].Episode, len(byFile) == 1), packed, src, dest, subs)
		for _, k := range keys {
			results[k] = done{f, subs}
		}
	}
	if len(results) == 0 {
		msg := i18n.T("no episode could be imported")
		if len(errs) > 0 {
			msg = errs[0]
		}
		fail(msg, false)
		return
	}
	if moved {
		_ = a.Downloader().Remove(ctx, t.Hash, false)
	}
	a.Store.UpdateSeries(id, func(x *model.Series) {
		x.Downloads = withoutDownload(x.Downloads, hash)
		for _, k := range dl.Episodes {
			e := x.Episode(k.Season, k.Episode)
			if e == nil {
				continue
			}
			if r, ok := results[k]; ok {
				f := r.file
				e.File, e.Subtitles = &f, r.subs
				e.Status, e.StatusMessage, e.DownloadHash = model.StatusAvailable, "", ""
				continue
			}
			if strings.EqualFold(e.DownloadHash, hash) {
				e.DownloadHash = ""
				if e.File != nil {
					e.Status = model.StatusAvailable
				} else {
					e.Status, e.StatusMessage = model.StatusFailed, cmp.Or(refused[k], i18n.T("Not found in the download"))
				}
			}
		}
	})
	if len(results) == 1 {
		a.seriesHistory(id, "imported", "%s %s imported into the library (%s)", s.Title, dl.Label, relQ.Name)
	} else {
		a.seriesHistory(id, "imported", "%s %s: %d episodes imported (%s)", s.Title, dl.Label, len(results), relQ.Name)
	}
	imported := slices.SortedFunc(maps.Keys(results), model.CompareEpisodes)
	a.announce(s.Title+" · "+importedLabel(dl, imported), SeriesRef(id))
	if !moved && !extracted {
		a.crossSeedAfterImport(SeriesRef(id), t.Hash, dl.Indexer, imported)
	}
	refs := make([]Ref, len(imported))
	for i, k := range imported {
		refs[i] = EpisodeRef(id, k.Season, k.Episode)
	}
	a.subtitlesAfterImport(refs...)
}

func seasonFolder(n int) string {
	if n == 0 {
		return "Specials"
	}
	return fmt.Sprintf("Season %02d", n)
}
