package app

import (
	"os"
	"path/filepath"
	"strings"

	"cinearr/internal/model"
)

// The files a torrent of the integrated client keeps for seeding, once it
// is imported: with the hard links of the import (the default), they are
// the files of the library themselves and take no space of their own; with
// a copy (another disk, or the copy mode), deleting them frees space.

// Share tells what deleting the files of an imported torrent would do.
type Share struct {
	Title string `json:"title"` // film or series of the library that comes from it
	// Linked: a file of the torrent is a file of the library (hard link):
	// deleting the files of the torrent only stops the seeding.
	Linked   bool  `json:"linked"`
	Freeable int64 `json:"freeable"` // bytes freed
}

// libraryFiles returns the files of the library (videos and subtitles),
// and those of each torrent imported, by hash.
func (a *App) libraryFiles() (all []string, byTorrent map[string][]string, titles map[string]string) {
	byTorrent, titles = map[string][]string{}, map[string]string{}
	addFile := func(f *model.MovieFile, subs []model.SubtitleFile, title string) {
		if f == nil {
			return
		}
		all = append(all, f.Path)
		for _, s := range subs {
			all = append(all, s.Path)
		}
		if h := strings.ToUpper(f.TorrentHash); h != "" {
			byTorrent[h] = append(byTorrent[h], f.Path)
			titles[h] = title
		}
	}
	for _, m := range a.Store.Movies() {
		addFile(m.File, m.Subtitles, m.Title)
	}
	for _, s := range a.Store.AllSeries() {
		for _, season := range s.Seasons {
			for _, e := range season.Episodes {
				addFile(e.File, e.Subtitles, s.Title)
			}
		}
	}
	return all, byTorrent, titles
}

// keepFile tells whether the integrated client must leave a file alone
// when it deletes the files of a torrent downloaded in dir: a file of the
// library (a film, an episode, their subtitles), or any file of a library
// folder that the download folder is not part of.
func (a *App) keepFile(p, dir string) bool { return a.keeper()(p, dir) }

// keeper is keepFile with the files of the library read once.
func (a *App) keeper() func(p, dir string) bool {
	all, _, _ := a.libraryFiles()
	st := a.Store.Settings()
	roots := []string{st.LibraryPath, st.SeriesPath}
	return func(p, dir string) bool {
		for _, f := range all {
			if samePath(p, f) {
				return true
			}
		}
		for _, root := range roots {
			if root != "" && within(p, root) && !within(dir, root) {
				return true
			}
		}
		return false
	}
}

// Shares tells, for each torrent of the integrated client imported into
// the library, whether its files take space of their own.
func (a *App) Shares() map[string]Share {
	out := map[string]Share{}
	e := a.Engine()
	if e == nil || !e.Started() {
		return out
	}
	_, byTorrent, titles := a.libraryFiles()
	keep := a.keeper()
	for _, t := range e.List() {
		lib, ok := byTorrent[strings.ToUpper(t.Hash)]
		if !ok {
			continue
		}
		var libInfo []os.FileInfo
		for _, p := range lib {
			if fi, err := os.Stat(p); err == nil {
				libInfo = append(libInfo, fi)
			}
		}
		sh := Share{Title: titles[strings.ToUpper(t.Hash)]}
		files, _ := e.Files(t.Hash)
		for _, f := range files {
			p := filepath.Join(t.SavePath, filepath.FromSlash(f.Path))
			fi, err := os.Stat(p)
			if err != nil {
				continue
			}
			if keep(p, t.SavePath) {
				sh.Linked = true
				continue
			}
			same := false
			for _, l := range libInfo {
				same = same || os.SameFile(fi, l)
			}
			if same {
				sh.Linked = true
			} else {
				sh.Freeable += fi.Size()
			}
		}
		out[t.Hash] = sh
	}
	return out
}

// RemoveTorrent removes a torrent from the integrated client, with its
// files when asked: never a file of the library.
func (a *App) RemoveTorrent(hash string, files bool) error {
	e := a.Engine()
	if e == nil {
		return nil
	}
	return e.Remove(hash, files, a.keeper())
}
