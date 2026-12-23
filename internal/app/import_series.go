package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"cinearr/internal/decision"
	"cinearr/internal/diag"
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

// mapEpisodeFiles assigns the videos of a download to the episodes it was
// grabbed for.
func mapEpisodeFiles(videos []video, d model.SeriesDownload) map[model.EpisodeKey]string {
	out := map[model.EpisodeKey]string{}
	wanted := map[model.EpisodeKey]bool{}
	seasons := map[int]bool{}
	for _, k := range d.Episodes {
		wanted[k] = true
		seasons[k.Season] = true
	}
	for _, v := range videos {
		base := filepath.Base(v.path)
		pe := parser.ParseEpisodeTitle(base)
		if pe == nil || len(pe.Episodes) == 0 {
			// the folder may carry the numbers ("S02E05/file.mkv")
			pe = parser.ParseEpisodeTitle(filepath.Base(filepath.Dir(v.path)))
		}
		if pe != nil && len(pe.Episodes) > 0 {
			for _, e := range pe.Episodes {
				if k := (model.EpisodeKey{Season: pe.Season, Episode: e}); wanted[k] {
					out[k] = v.path
				}
			}
			continue
		}
		if len(seasons) != 1 {
			continue
		}
		if m := leadingNumber.FindStringSubmatch(parser.RemoveFileExtension(base)); m != nil {
			n, _ := strconv.Atoi(m[1])
			for s := range seasons {
				if k := (model.EpisodeKey{Season: s, Episode: n}); wanted[k] {
					out[k] = v.path
				}
			}
		}
	}
	// a single-episode release with one unnamed video
	if rel := parser.ParseEpisodeTitle(d.ReleaseTitle); len(out) == 0 && len(videos) == 1 && len(d.Episodes) == 1 && (rel == nil || !rel.FullSeason) {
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
	content, msg := a.locate(t)
	if msg != "" {
		fail(msg, false)
		return
	}
	videos, problem := scanDownload(content, 150<<20, st.RejectedExtensions)
	if problem != "" {
		fail(problem, true)
		return
	}
	mapped := mapEpisodeFiles(videos, dl)
	if len(mapped) == 0 {
		fail(i18n.T("no file matches the selected episodes"), true)
		return
	}

	relQ := parser.ParseQuality(dl.ReleaseTitle).Quality
	langs, group := []string{}, ""
	if pe := parser.ParseEpisodeTitle(dl.ReleaseTitle); pe != nil {
		langs = decision.EffectiveLanguages(dl.ReleaseTitle, pe.Languages, st.Profile, s.OriginalLanguage)
		group = pe.ReleaseGroup
	}
	seriesDir := filepath.Join(st.SeriesPath, cleanFileName(fmt.Sprintf("%s (%d)", s.Title, s.Year)))

	// a file holding several episodes (S02E01E02) is imported once
	byFile := map[string][]model.EpisodeKey{}
	for k, v := range mapped {
		byFile[v] = append(byFile[v], k)
	}
	paths := make([]string, 0, len(byFile))
	for v := range byFile {
		paths = append(paths, v)
	}
	sort.Strings(paths)
	type done struct {
		file model.MovieFile
		subs []model.SubtitleFile
	}
	results := map[model.EpisodeKey]done{}
	var errs []string
	for _, src := range paths {
		keys := byFile[src]
		sort.Slice(keys, func(i, j int) bool { return keys[i].Episode < keys[j].Episode })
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
		dest := filepath.Join(seriesDir, seasonFolder(keys[0].Season), name+strings.ToLower(filepath.Ext(src)))
		seed, err := a.place(src, dest, first.File, t.Hash)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		var size int64
		if fi, err := os.Stat(dest); err == nil {
			size = fi.Size()
		}
		f := model.MovieFile{Path: dest, Size: size, QualityID: q.ID, QualityName: q.Name, ReleaseTitle: dl.ReleaseTitle,
			ReleaseGroup: group, Languages: langs, Imported: time.Now(), TorrentHash: seed}
		readTracks(&f) // the subtitles inside the video
		subs := a.replaceFile(first.File, dest, first.Subtitles)
		subs = importReleaseSubtitles(releaseSubtitles(content, src, keys[0].Season, keys[0].Episode, len(byFile) == 1), src, dest, subs)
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
	if st.ImportMode == "move" {
		_ = a.Downloader().Remove(ctx, t.Hash, false)
	}
	notFound := i18n.T("Not found in the download")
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
					e.Status, e.StatusMessage = model.StatusFailed, notFound
				}
			}
		}
	})
	if len(results) == 1 {
		a.seriesHistory(id, "imported", "%s %s imported into the library (%s)", s.Title, dl.Label, relQ.Name)
	} else {
		a.seriesHistory(id, "imported", "%s %s: %d episodes imported (%s)", s.Title, dl.Label, len(results), relQ.Name)
	}
	if st.ImportMode != "move" {
		keys := make([]model.EpisodeKey, 0, len(results))
		for k := range results {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			return keys[i].Season < keys[j].Season || keys[i].Season == keys[j].Season && keys[i].Episode < keys[j].Episode
		})
		a.crossSeedAfterImport(SeriesRef(id), t.Hash, dl.Indexer, keys)
	}
	if st.Subtitles.Auto {
		keys := make([]model.EpisodeKey, 0, len(results))
		for k := range results {
			keys = append(keys, k)
		}
		diag.Go("automatic episode subtitles", func() {
			for _, k := range keys {
				c, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				if err := a.AutoSubtitles(c, EpisodeRef(id, k.Season, k.Episode)); err != nil {
					a.Log.Printf("automatic subtitles (series %d %v): %v", id, k, err)
				}
				cancel()
			}
		})
	}
}

func seasonFolder(n int) string {
	if n == 0 {
		return "Specials"
	}
	return fmt.Sprintf("Season %02d", n)
}
