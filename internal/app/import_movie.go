package app

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"cinearr/internal/decision"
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
		if _, ok := a.download(MovieRef(id), t.Hash); !ok {
			return // cancelled meanwhile
		}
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
	content, files, videos, problem, refused := a.readDownload(ctx, *m.Download, t, 400<<20)
	if problem != "" {
		fail(problem, refused)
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
	dest := filepath.Join(s.LibraryPath, folder, name+quality.Extension(filepath.Base(main.path)))
	defer a.mine(dest)()
	hash, err := a.place(MovieRef(id), t.Hash, main, dest, m.File)
	if err != nil {
		fail(a.reason(err), false)
		return
	}
	if hash == "" {
		_ = a.Downloader().Remove(ctx, t.Hash, false)
	}
	subs := a.replaceFile(m.File, dest, m.Subtitles)
	// the subtitle files of the release come along (a "Subs" folder, or
	// files named after the video)
	files, packed := withPackedSubtitles(files, videos)
	subs = importReleaseSubtitles(releaseSubtitles(content, files, packed, main.path, 0, 0, true), packed, main.path, dest, subs)

	langs, group := []string{}, ""
	if parsed != nil {
		langs = decision.EffectiveLanguages(m.Download.ReleaseTitle, parsed.Languages, s.Profile, m.OriginalLanguage)
		group = parsed.ReleaseGroup
	}
	file := model.MovieFile{Path: dest, Size: main.size, QualityID: q.ID, QualityName: q.Name,
		ReleaseTitle: m.Download.ReleaseTitle, ReleaseGroup: group, Languages: langs, Imported: time.Now(),
		TorrentHash: hash, Archived: main.archive != ""}
	readTracks(&file) // the subtitles inside the video
	readHDR(&file)
	a.Store.UpdateMovie(id, func(mv *model.Movie) {
		f := file
		mv.File = &f
		mv.Download = nil
		mv.Status = model.StatusAvailable
		mv.StatusMessage = ""
		mv.Subtitles = subs
	})
	if m.File != nil && m.File.Path != dest {
		a.history(id, "upgraded", "Previous file replaced (%s → %s)", m.File.QualityName, q.Name)
	}
	a.history(id, "imported", "%s imported into the library (%s)", m.Title, q.Name)
	a.announce(m.Title, MovieRef(id))
	if !file.Archived {
		a.crossSeedAfterImport(MovieRef(id), hash, m.Download.Indexer, nil)
	}
	a.subtitlesAfterImport(MovieRef(id))
}
