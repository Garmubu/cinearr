package app

import (
	"errors"
	"slices"

	"cinearr/internal/mediainfo"
	"cinearr/internal/model"
	"cinearr/internal/parser"
	"cinearr/internal/quality"
)

// readHDR reads, once, the formats of HDR of the video f. The video itself is
// surer than the name of its release, which counts when it says nothing of its
// colours, and for HDR10+, which it does not tell from HDR10. A file that
// cannot be opened now (a disk asleep) is read again later.
func readHDR(f *model.MovieFile) {
	if f.HDRRead {
		return
	}
	named := parser.ParseHDR(f.ReleaseTitle)
	formats, known, err := mediainfo.HDR(f.Path)
	if i := slices.Index(formats, quality.HDR10); i >= 0 && slices.Contains(named, quality.HDR10Plus) {
		formats[i] = quality.HDR10Plus
	}
	if !known {
		formats = named
	}
	f.HDR, f.HDRRead = formats, err == nil || errors.Is(err, mediainfo.ErrFormat)
}

// libraryHDR reads the videos imported before their HDR was looked at: once
// each, one after the other, at the launch.
func (a *App) libraryHDR() {
	// read returns what the video f says, nil when there is nothing new
	read := func(f *model.MovieFile) *model.MovieFile {
		if f == nil || f.HDRRead {
			return nil
		}
		readHDR(f)
		if !f.HDRRead {
			return nil
		}
		return f
	}
	// keep notes it, unless another video took its place meanwhile
	keep := func(f, now *model.MovieFile) {
		if f != nil && f.Path == now.Path && f.Size == now.Size {
			f.HDR, f.HDRRead = now.HDR, true
		}
	}
	for _, m := range a.Store.Movies() {
		if f := read(m.File); f != nil {
			a.later().UpdateMovie(m.TmdbID, func(x *model.Movie) { keep(x.File, f) })
		}
	}
	for _, s := range a.Store.AllSeries() {
		found := map[model.EpisodeKey]*model.MovieFile{}
		for e := range s.AllEpisodes() {
			if f := read(e.File); f != nil {
				found[model.EpisodeKey{Season: e.Season, Episode: e.Number}] = f
			}
		}
		if len(found) == 0 {
			continue
		}
		a.later().UpdateSeries(s.TmdbID, func(x *model.Series) {
			for k, f := range found {
				if e := x.Episode(k.Season, k.Episode); e != nil {
					keep(e.File, f)
				}
			}
		})
	}
	_ = a.Store.Flush()
}
