package app

import (
	"context"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"cinearr/internal/decision"
	"cinearr/internal/dlclient"
	"cinearr/internal/i18n"
	"cinearr/internal/indexer"
	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
	"cinearr/internal/parser"
	"cinearr/internal/torrent"
)

// Releases: fetching the .torrent or magnet, safety checks before the
// download, and the torrent client.

// testSearch is the search run by the "Test" button of an indexer.
func testSearch(ctx context.Context, s indexer.Searcher) ([]model.Release, error) {
	if t, ok := s.(interface{ TestQuery() cardigann.Query }); ok {
		// a built-in indexer: the latest films, or episodes on a site for series only
		return s.Search(ctx, t.TestQuery())
	}
	rels, err := s.Search(ctx, cardigann.Query{Categories: []int{2000}})
	if err == nil && len(rels) == 0 {
		// some sites return nothing without keywords
		rels, err = s.Search(ctx, cardigann.Query{Keywords: "2023", Categories: []int{2000}})
	}
	return rels, err
}

func (a *App) searcherFor(ctx context.Context, rel model.Release) (indexer.Searcher, error) {
	for _, c := range a.Store.Settings().Indexers {
		if c.ID == rel.IndexerID {
			return a.Indexer.Get(ctx, c)
		}
	}
	return nil, i18n.Errorf("indexer %q not found (deleted?)", rel.Indexer)
}

// indexerTag is the label that names, in the torrent client, the indexer a
// release comes from, the private trackers apart: the user sees which
// torrents must keep seeding. A label cannot hold a comma.
func indexerTag(name string, private bool) string {
	name = strings.Join(strings.Fields(strings.ReplaceAll(name, ",", " ")), " ")
	switch {
	case name == "":
		return ""
	case private:
		return i18n.Tf("private-indexer:%s", name)
	}
	return i18n.Tf("indexer:%s", name)
}

// releasePrivate reports whether rel comes from a private tracker: as the
// search marked it, or as its indexer is now.
func (a *App) releasePrivate(ctx context.Context, rel model.Release) bool {
	if rel.Private {
		return true
	}
	for _, c := range a.Store.Settings().Indexers {
		if c.ID == rel.IndexerID {
			return a.Indexer.IsPrivate(ctx, c)
		}
	}
	return false
}

// send fetches the .torrent (or magnet) of a release for the film or the
// series r, inspects its file list and adds it to the torrent client. A
// release on the blocklist is refused; one refused for its content goes on
// the blocklist.
func (a *App) send(ctx context.Context, r Ref, rel model.Release) (*model.Download, error) {
	dc := a.Downloader()
	var res *cardigann.DownloadResult
	var dlErr error
	if rel.DownloadURL != "" {
		s, err := a.searcherFor(ctx, rel)
		if err != nil {
			return nil, err
		}
		res, dlErr = s.Download(ctx, rel.DownloadURL)
	}
	if (res == nil || dlErr != nil) && rel.MagnetURL != "" {
		res, dlErr = &cardigann.DownloadResult{Magnet: rel.MagnetURL}, nil
	}
	if (res == nil || dlErr != nil) && rel.InfoHash != "" && !rel.Private {
		res, dlErr = &cardigann.DownloadResult{Magnet: torrent.BuildMagnet(rel.InfoHash, rel.Title)}, nil
	}
	if dlErr != nil {
		return nil, dlErr
	}
	if res == nil {
		return nil, i18n.New("no usable link for this release")
	}

	var labels []string
	private := a.releasePrivate(ctx, rel)
	if tag := indexerTag(rel.Indexer, private); tag != "" {
		labels = append(labels, tag)
	}
	q := parser.ParseQuality(rel.Title).Quality
	dl := &model.Download{ReleaseTitle: rel.Title, Indexer: rel.Indexer, QualityID: q.ID, QualityName: q.Name,
		Size: rel.Size, Added: time.Now(), State: "queued"}

	if len(res.Torrent) > 0 {
		info, err := torrent.Parse(res.Torrent)
		if err != nil {
			return nil, i18n.Errorf("invalid .torrent file: %w", err)
		}
		if a.blocklisted(r, info.InfoHash) {
			return nil, i18n.New("release already on the blocklist")
		}
		rep := torrent.Inspect(info.Files, a.Store.Settings().RejectedExtensions)
		if !rep.OK {
			problems := strings.Join(rep.Problems, " ; ")
			_ = a.Store.AddBlocklist(r.blockEntry(rel.Title, info.InfoHash, rel.Indexer, problems))
			a.recordFor(r, "blocked", "Release refused before download (%s): %s", rel.Title, problems)
			return nil, i18n.Errorf("dangerous or suspicious content: %s", problems)
		}
		if rel.Size > 0 && info.Size > 0 && absDiff(rel.Size, info.Size) > rel.Size/5 {
			a.recordFor(r, "warning", "Announced size (%s) differs from the real content (%s) for %s",
				decision.HumanSize(rel.Size), decision.HumanSize(info.Size), rel.Title)
		}
		dl.Hash = info.InfoHash
		dl.Size = info.Size
		dl.Checked, dl.Archived = true, rep.Archived
		name := cleanFileName(rel.Title) + ".torrent"
		if err := dc.Add(ctx, dlclient.AddRequest{File: res.Torrent, FileName: name, Hash: info.InfoHash, Tag: r.tag(), Labels: labels, Private: private}); err != nil {
			return nil, err
		}
	} else {
		mg, err := torrent.ParseMagnet(res.Magnet)
		if err != nil {
			return nil, err
		}
		if a.blocklisted(r, mg.InfoHash) {
			return nil, i18n.New("release already on the blocklist")
		}
		dl.Hash = mg.InfoHash
		if err := dc.Add(ctx, dlclient.AddRequest{Magnet: res.Magnet, Hash: mg.InfoHash, Tag: r.tag(), Labels: labels, Private: private}); err != nil {
			return nil, err
		}
	}
	return dl, nil
}

func absDiff(a, b int64) int64 {
	if a > b {
		return a - b
	}
	return b - a
}

// cleanFileName removes characters that are invalid on Windows, macOS or
// Linux file systems. Accents and other scripts are kept.
func cleanFileName(s string) string {
	s = strings.ToValidUTF8(s, "") // bytes of another encoding (a release name)
	s = strings.Map(func(r rune) rune {
		switch {
		case r < 32:
			return -1
		case strings.ContainsRune(`<>:"/\|?*`, r):
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	s = strings.TrimRight(s, ". ")
	if s == "" {
		s = "video"
	}
	if len(s) > 180 {
		// cut on a whole character: half an "é" is not a valid name
		cut := 180
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = strings.TrimRight(s[:cut], ". ")
	}
	// names Windows keeps for devices, even with an extension
	if base, _, _ := strings.Cut(s, "."); windowsReserved[strings.ToUpper(strings.TrimSpace(base))] {
		s = "_" + s
	}
	return s
}

// windowsReserved are the names of devices that Windows refuses for files
// and folders.
var windowsReserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true}

// mapPath converts a path reported by the torrent client to a local path.
func (a *App) mapPath(p string) string {
	for _, m := range a.Store.Settings().PathMappings {
		if m.Remote != "" && strings.HasPrefix(p, m.Remote) {
			rest := strings.TrimPrefix(p, m.Remote)
			rest = strings.TrimLeft(strings.ReplaceAll(rest, "\\", "/"), "/")
			return filepath.Join(m.Local, filepath.FromSlash(rest))
		}
	}
	return p
}
