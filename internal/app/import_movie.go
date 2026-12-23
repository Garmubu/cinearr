package app

import (
	"context"
	"fmt"
	"path/filepath"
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

// Import of a finished download of a film (see importer.go).

// importDownload hardlinks (copies / moves) the video into
// "<films folder>/Title (Year)/" after checking the download again.
func (a *App) importDownload(ctx context.Context, id int, t dlclient.Torrent) {
	m, ok := a.Store.Movie(id)
	if !ok || m.Download == nil {
		return
	}
	s := a.Store.Settings()
	fail := func(msg string, block bool) {
		if block {
			_ = a.Downloader().Remove(ctx, t.Hash, true)
			a.failDownload(MovieRef(id), *m.Download, nil, msg, true)
			return
		}
		a.Store.UpdateMovie(id, func(mv *model.Movie) {
			mv.Status = model.StatusFailed
			mv.StatusMessage = i18n.Tf("Import failed: %s", msg)
		})
		a.history(id, "failed", "Import of %s failed: %s", m.Title, msg)
	}
	if s.LibraryPath == "" {
		fail(i18n.T("library folder not configured"), false)
		return
	}
	content, msg := a.locate(t)
	if msg != "" {
		fail(msg, false)
		return
	}
	videos, problem := scanDownload(content, 400<<20, s.RejectedExtensions)
	if problem != "" {
		fail(problem, true)
		return
	}
	main := videos[0]
	for _, v := range videos[1:] {
		if v.size > main.size {
			main = v
		}
	}

	parsed := parser.ParseMovieTitle(m.Download.ReleaseTitle, false)
	q := parser.ParseQuality(m.Download.ReleaseTitle).Quality
	if q.ID == quality.Unknown.ID {
		q = parser.ParseQuality(filepath.Base(main.path)).Quality
	}
	folder := cleanFileName(fmt.Sprintf("%s (%d)", m.Title, m.Year))
	name := folder
	if parsed != nil && parsed.Edition != "" {
		name += " {edition-" + cleanFileName(parsed.Edition) + "}"
	}
	if q.ID != quality.Unknown.ID {
		name += " [" + q.Name + "]"
	}
	dest := filepath.Join(s.LibraryPath, folder, name+strings.ToLower(filepath.Ext(main.path)))
	hash, err := a.place(main.path, dest, m.File, t.Hash)
	if err != nil {
		fail(err.Error(), false)
		return
	}
	if s.ImportMode == "move" {
		_ = a.Downloader().Remove(ctx, t.Hash, false)
	}
	if m.File != nil && m.File.Path != dest {
		a.history(id, "upgraded", "Previous file replaced (%s → %s)", m.File.QualityName, q.Name)
	}
	subs := a.replaceFile(m.File, dest, m.Subtitles)
	// the subtitle files of the release come along (a "Subs" folder, or
	// files named after the video)
	subs = importReleaseSubtitles(releaseSubtitles(content, main.path, 0, 0, true), main.path, dest, subs)

	langs, group := []string{}, ""
	if parsed != nil {
		langs = decision.EffectiveLanguages(m.Download.ReleaseTitle, parsed.Languages, s.Profile, m.OriginalLanguage)
		group = parsed.ReleaseGroup
	}
	file := model.MovieFile{Path: dest, Size: main.size, QualityID: q.ID, QualityName: q.Name,
		ReleaseTitle: m.Download.ReleaseTitle, ReleaseGroup: group, Languages: langs, Imported: time.Now(), TorrentHash: hash}
	readTracks(&file) // the subtitles inside the video
	a.Store.UpdateMovie(id, func(mv *model.Movie) {
		f := file
		mv.File = &f
		mv.Download = nil
		mv.Status = model.StatusAvailable
		mv.StatusMessage = ""
		mv.Subtitles = subs
	})
	a.history(id, "imported", "%s imported into the library (%s)", m.Title, q.Name)
	a.crossSeedAfterImport(MovieRef(id), hash, m.Download.Indexer, nil)
	if s.Subtitles.Auto {
		diag.Go("automatic subtitles", func() {
			c, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			if err := a.AutoSubtitles(c, MovieRef(id)); err != nil {
				a.Log.Printf("automatic subtitles (%d): %v", id, err)
			}
		})
	}
}
