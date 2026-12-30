package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cinearr/internal/model"
)

// fixture copies a video of internal/mediainfo/testdata under another name.
func fixture(t *testing.T, name, to string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "mediainfo", "testdata", filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	write(t, to, b)
}

// The video tells whether it is in HDR; the name of its release counts for
// what the video does not say.
func TestReadHDR(t *testing.T) {
	for _, c := range []struct{ video, release, want string }{
		{"hdr/hdr10.mkv", "Film.2021.2160p.BluRay.x265-GRP", "HDR10"},
		{"hdr/hdr10.mp4", "Film", "HDR10"},
		{"hdr/hdr10.mkv", "Film.2021.2160p.BluRay.HDR10+.x265-GRP", "HDR10+"},
		{"hdr/hdr10.mkv", "Film.2021.2160p.BluRay.HDR.x265-GRP", "HDR10"},
		{"hdr/hlg.mkv", "Film.2021.2160p.WEB.HDR10+-GRP", "HLG"},
		{"hdr/sdr.mkv", "Film.2021.2160p.BluRay.DV.HDR10.x265-GRP", ""},
		{"hdr/sdr.mp4", "Film.2021.1080p.BluRay.x265-GRP", ""},
		{"hevc-dts.mkv", "Film.2021.2160p.WEB-DL.DV.HDR10.H.265-GRP", "Dolby Vision HDR10"}, // nothing about its colours
		{"formats/film.ts", "Film.2021.2160p.HDTV.HLG-GRP", "HLG"},                          // a format that is not read
		{"formats/film.avi", "Film.2021.DVDRip.XviD-GRP", ""},
	} {
		p := filepath.Join(t.TempDir(), "film"+filepath.Ext(c.video))
		fixture(t, c.video, p)
		f := model.MovieFile{Path: p, ReleaseTitle: c.release}
		if readHDR(&f); strings.Join(f.HDR, " ") != c.want || !f.HDRRead {
			t.Errorf("%s, %s: %v %v instead of %q", c.video, c.release, f.HDR, f.HDRRead, c.want)
		}
	}
	f := model.MovieFile{Path: filepath.Join(t.TempDir(), "film.mkv"), ReleaseTitle: "Film.2021.2160p.DV-GRP"}
	if readHDR(&f); !slices.Equal(f.HDR, []string{"Dolby Vision"}) || f.HDRRead {
		t.Errorf("a file that cannot be opened: %v %v", f.HDR, f.HDRRead)
	}
}

// The files imported by an earlier version are read once at the launch; one
// that is not there (a disk unplugged) is read when it is back.
func TestLibraryHDR(t *testing.T) {
	a := testApp(t)
	dir := t.TempDir()
	film, away, episode := filepath.Join(dir, "Film (2021).mkv"), filepath.Join(dir, "disk", "Away (2021).mkv"), filepath.Join(dir, "S01E01.mp4")
	fixture(t, "hdr/hdr10.mkv", film)
	fixture(t, "hdr/hlg.mp4", episode)
	for id, p := range map[int]string{1: film, 2: away} {
		if err := a.Store.PutMovie(model.Movie{TmdbID: id, Title: "Film", File: &model.MovieFile{Path: p, TracksRead: true}}); err != nil {
			t.Fatal(err)
		}
	}
	file := func() *model.MovieFile { return &model.MovieFile{Path: episode, TracksRead: true} }
	if err := a.Store.PutSeries(model.Series{TmdbID: 3, Title: "Serie", Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{
		{Season: 1, Number: 1, File: file()}, {Season: 1, Number: 2, File: file()}, {Season: 1, Number: 3}}}}}); err != nil {
		t.Fatal(err)
	}
	check := func(what string, first, second, third []string) {
		t.Helper()
		m1, _ := a.Store.Movie(1)
		m2, _ := a.Store.Movie(2)
		s, _ := a.Store.Series(3)
		for i, f := range map[int]*model.MovieFile{1: m1.File, 2: m2.File, 3: s.Episode(1, 1).File, 4: s.Episode(1, 2).File} {
			want := [][]string{first, second, third, third}[i-1]
			if !slices.Equal(f.HDR, want) || f.HDRRead != (want != nil) || !f.TracksRead {
				t.Errorf("%s, %s: %v %v instead of %v", what, f.Path, f.HDR, f.HDRRead, want)
			}
		}
	}
	a.libraryHDR()
	check("first launch", []string{"HDR10"}, nil, []string{"HLG"})
	if err := os.MkdirAll(filepath.Dir(away), 0o755); err != nil {
		t.Fatal(err)
	}
	fixture(t, "hdr/hdr10.mp4", away)
	fixture(t, "hdr/sdr.mkv", film) // read already: it is not again
	a.libraryHDR()
	check("the disk is back", []string{"HDR10"}, []string{"HDR10"}, []string{"HLG"})
}
