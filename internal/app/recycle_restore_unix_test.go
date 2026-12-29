//go:build unix

package app

import (
	"os"
	"path/filepath"
	"testing"

	"cinearr/internal/model"
)

// TestRestoreDenied: a folder where the user has no right leaves both versions where
// they are, and is named.
func TestRestoreDenied(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("the administrator has every right")
	}
	for _, days := range []int{7, 0} {
		b := newBinLibrary(t)
		b.upgrade(MovieRef(27205), inceptionUH, "better")
		b.upgrade(episode1, "Twin Peaks (1990)/Season 2/Twin Peaks - S02E01 [Bluray-1080p].mkv", "better episode")
		s := b.Store.Settings()
		s.RecycleDays = days
		if err := b.Store.SaveSettings(s); err != nil {
			t.Fatal(err)
		}
		before := b.tree()
		film, season := filepath.Join(b.films, "Inception (2010)"), filepath.Join(b.series, "Twin Peaks (1990)", "Season 2")
		again := []func(){without(t, film, 0o555), without(t, season, 0o555)}
		res := b.restoreAll(b.ids(), b.ids())
		if res.Restored != 0 || len(res.Failed) != 2 {
			t.Fatalf("result %+v", res)
		}
		for i, at := range map[string]string{"Inception (2010)": film, "Twin Peaks S02E01": season} {
			found := false
			for _, f := range res.Failed {
				found = found || f.Title == i && f.Reason == "Cinearr cannot write in the folder "+at+". Check your rights on this folder."
			}
			if !found {
				t.Errorf("%d days, %s: %+v", days, i, res.Failed)
			}
		}
		b.want("refused", before)
		if file, _ := b.of(MovieRef(27205)); !has(file, filepath.Join(b.films, filepath.FromSlash(inceptionUH))) {
			t.Errorf("film %+v", file)
		}
		for _, f := range again {
			f()
		}
		if res := b.restoreAll(b.ids(), b.ids()); res.Restored != 2 {
			t.Fatalf("result %+v", res)
		}
	}

	// a film that is no longer in the library is not added
	b := newBinLibrary(t)
	b.recycle(b.video(b.films, "The Matrix (1999)/The Matrix (1999).mkv", "matrix"))
	removeIfEmpty(filepath.Join(b.films, "The Matrix (1999)"))
	without(t, b.films, 0o555)
	if res := b.restoreAll(b.ids(), nil); len(res.Failed) != 1 {
		t.Fatalf("result %+v", res)
	}
	if _, ok := b.Store.Movie(603); ok {
		t.Error("the film is in the library without its file")
	}
	if m, _ := b.Store.Movie(27205); m.Status != model.StatusAvailable {
		t.Errorf("film %+v", m)
	}
}
