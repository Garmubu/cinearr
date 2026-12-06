package app

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cinearr/internal/store"
)

// binApp is an App whose films and series folders hold recycle bins.
func binApp(t *testing.T) (a *App, films, series string) {
	t.Helper()
	dir := t.TempDir()
	films, series = filepath.Join(dir, "Films"), filepath.Join(dir, "Series")
	st, err := store.Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	s := st.Settings()
	s.LibraryPath, s.SeriesPath = films, series
	if err := st.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	return New(st, log.New(io.Discard, "", 0)), films, series
}

// writeSized creates a file of n bytes, with its folders.
func writeSized(t *testing.T, p string, n int) { t.Helper(); write(t, p, make([]byte, n)) }

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

// The bins of the films and series folders are listed by item: a video
// with the subtitles named after it, every other file alone; the most
// recent day first, with the total size.
func TestRecycleBinList(t *testing.T) {
	a, films, series := binApp(t)
	fbin, sbin := filepath.Join(films, RecycleDir), filepath.Join(series, RecycleDir)
	writeSized(t, filepath.Join(fbin, "2026-12-01", "Inception (2010)", "Inception (2010) [Bluray-1080p].mkv"), 1000)
	writeSized(t, filepath.Join(fbin, "2026-12-01", "Inception (2010)", "Inception (2010) [Bluray-1080p].fr.srt"), 10)
	writeSized(t, filepath.Join(fbin, "2026-12-01", "Inception (2010)", "Inception (2010) [Bluray-1080p].en.forced.srt"), 5)
	writeSized(t, filepath.Join(fbin, "2026-12-01", "Inception (2010)", "notes.txt"), 3)
	writeSized(t, filepath.Join(sbin, "2026-12-05", "Twin Peaks (1990)", "Season 02", "Twin Peaks - S02E01.mkv"), 2000)
	writeSized(t, filepath.Join(fbin, "not-a-day", "x.mkv"), 7) // not written by Cinearr: left alone

	b := a.RecycleBin()
	if len(b.Items) != 3 || b.Size != 3018 || b.Days != 7 {
		t.Fatalf("bin = %+v", b)
	}
	ep, film, notes := b.Items[0], b.Items[1], b.Items[2]
	if ep.ID != "series/2026-12-05/Twin Peaks (1990)/Season 02/Twin Peaks - S02E01.mkv" || ep.Kind != "series" ||
		ep.Folder != "Twin Peaks (1990)/Season 02" || ep.Day != "2026-12-05" || ep.Size != 2000 {
		t.Errorf("episode = %+v", ep)
	}
	if film.Name != "Inception (2010) [Bluray-1080p].mkv" || film.Kind != "movies" || film.Folder != "Inception (2010)" ||
		film.Size != 1015 || film.Others != 2 || film.Day != "2026-12-01" {
		t.Errorf("film = %+v", film)
	}
	if notes.Name != "notes.txt" || notes.Size != 3 || notes.Others != 0 {
		t.Errorf("other file = %+v", notes)
	}
}

// Deleting a selection deletes those items only (the video with its
// subtitles) and the folders left empty; emptying deletes everything.
func TestDeleteRecycled(t *testing.T) {
	a, films, series := binApp(t)
	fbin, sbin := filepath.Join(films, RecycleDir), filepath.Join(series, RecycleDir)
	video := filepath.Join(fbin, "2026-12-01", "Inception (2010)", "Inception (2010).mkv")
	sub := filepath.Join(fbin, "2026-12-01", "Inception (2010)", "Inception (2010).fr.srt")
	other := filepath.Join(fbin, "2026-12-02", "Heat (1995)", "Heat (1995).mkv")
	ep := filepath.Join(sbin, "2026-12-05", "Twin Peaks (1990)", "Season 02", "Twin Peaks - S02E01.mkv")
	writeSized(t, video, 1000)
	writeSized(t, sub, 10)
	writeSized(t, other, 500)
	writeSized(t, ep, 2000)

	res, err := a.DeleteRecycled([]string{"movies/2026-12-01/Inception (2010)/Inception (2010).mkv", "movies/gone.mkv"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Deleted != 1 || res.Freed != 1010 || len(res.Items) != 2 || res.Size != 2500 {
		t.Errorf("after the selection: %+v", res)
	}
	if exists(video) || exists(sub) || exists(filepath.Join(fbin, "2026-12-01")) {
		t.Error("the item, or its empty day folder, is still there")
	}
	if !exists(other) || !exists(ep) {
		t.Error("an item not selected was deleted")
	}

	res, err = a.DeleteRecycled(nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if res.Deleted != 2 || len(res.Items) != 0 || res.Size != 0 {
		t.Errorf("after emptying: %+v", res)
	}
	if exists(fbin) || exists(sbin) {
		t.Error("the empty bins are still there")
	}
	if !exists(films) || !exists(series) {
		t.Error("a library folder was deleted")
	}
}

// Nothing outside the bins can be deleted: an id is only a name of the
// listing (a path in it does nothing), and the links of a bin are deleted
// without touching what they point to.
func TestDeleteRecycledStaysInTheBin(t *testing.T) {
	a, films, _ := binApp(t)
	fbin := filepath.Join(films, RecycleDir)
	outside := filepath.Join(filepath.Dir(films), "outside")
	secret := filepath.Join(outside, "keep.mkv")
	inLibrary := filepath.Join(films, "Heat (1995)", "Heat (1995).mkv")
	writeSized(t, secret, 10)
	writeSized(t, inLibrary, 10)
	writeSized(t, filepath.Join(fbin, "2026-12-01", "x.mkv"), 1)

	for _, id := range []string{
		"movies/2026-12-01/../../Heat (1995)/Heat (1995).mkv",
		"movies/../../outside/keep.mkv",
		secret,
		"../outside/keep.mkv",
		"movies/" + secret,
	} {
		if res, _ := a.DeleteRecycled([]string{id}, false); res.Deleted != 0 {
			t.Errorf("%q deleted %d items", id, res.Deleted)
		}
	}
	if err := removeRecycled(fbin, inLibrary); err == nil {
		t.Error("a file of the library was accepted")
	}
	if err := removeRecycled(fbin, filepath.Join(fbin, "x.mkv")); err == nil {
		t.Error("a file outside a day folder was accepted")
	}

	// links: to a folder outside, inside a day; a whole day that is a link
	linkDir := filepath.Join(fbin, "2026-12-01", "link")
	if err := os.Symlink(outside, linkDir); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(fbin, "2026-12-02")); err != nil {
		t.Fatal(err)
	}
	if err := removeRecycled(fbin, filepath.Join(linkDir, "keep.mkv")); err == nil {
		t.Error("a file reached through a link was accepted")
	}
	b := a.RecycleBin()
	for _, it := range b.Items {
		if strings.Contains(it.ID, "keep.mkv") || it.Day == "2026-12-02" {
			t.Errorf("listed through a link: %+v", it)
		}
	}
	if _, err := a.DeleteRecycled(nil, true); err != nil {
		t.Fatal(err)
	}
	if !exists(secret) || !exists(inLibrary) {
		t.Fatal("a file outside the bin was deleted")
	}
	if exists(linkDir) {
		t.Error("the link inside the bin was kept")
	}
}
