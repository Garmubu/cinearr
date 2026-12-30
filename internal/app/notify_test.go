package app

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"cinearr/internal/dlclient"
	"cinearr/internal/model"
)

// told collects the notifications of d, once the option is on.
func (d *checkedDownload) told(t *testing.T, kind string, on bool) func() []Notification {
	t.Helper()
	s := d.Store.Settings()
	if kind == dlclient.Builtin {
		s.Client = dlclient.Settings{Kind: kind, SavePath: t.TempDir(), Port: freePort(), RatioLimit: -1}
	}
	s.Client.Notify = on
	if err := d.Store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	shown := make(chan Notification, 10)
	d.Notify = func(n Notification) { shown <- n }
	return func() (all []Notification) {
		for {
			select {
			case n := <-shown:
				all = append(all, n)
			case <-time.After(200 * time.Millisecond):
				return all
			}
		}
	}
}

// One notification at the end of the import of a film or of an episode, with
// the integrated client and when the user asked for it; none for a failure,
// nor for what the reading of the folders finds.
func TestNotification(t *testing.T) {
	both(t, func(t *testing.T, d *checkedDownload, r Ref) {
		told := d.told(t, dlclient.Builtin, true)
		t.Cleanup(d.Close)
		if _, status, _ := d.importNow(r); status == model.StatusAvailable || told() != nil {
			t.Fatalf("a download whose files are not there: %s", status)
		}
		touchSize(t, filepath.Join(d.dir, "Serie.S01E01.mkv"), 1<<20)
		if _, status, message := d.importNow(r); status != model.StatusAvailable {
			t.Fatal(status, message)
		}
		want := Notification{Title: "Film", Text: "Ready to watch", Page: "#/movie/1"}
		if r.isSeries() {
			want = Notification{Title: "Serie · S01E01", Text: "Ready to watch", Page: "#/series/2"}
		}
		if got := told(); !slices.Equal(got, []Notification{want}) {
			t.Fatalf("%+v", got)
		}
		d.importNow(r) // the end of the import comes back
		d.scanLibrary(context.Background())
		if got := told(); got != nil {
			t.Fatalf("again: %+v", got)
		}
	})
	for _, c := range []struct {
		kind string
		on   bool
	}{{dlclient.Builtin, false}, {dlclient.QBittorrent, true}} {
		both(t, func(t *testing.T, d *checkedDownload, r Ref) {
			told := d.told(t, c.kind, c.on)
			t.Cleanup(d.Close)
			touchSize(t, filepath.Join(d.dir, "Serie.S01E01.mkv"), 1<<20)
			if _, status, message := d.importNow(r); status != model.StatusAvailable || told() != nil {
				t.Fatalf("%s, %v: %s %s", c.kind, c.on, status, message)
			}
		})
	}
}

// A season gives one notification, which names what is there.
func TestNotificationOfSeason(t *testing.T) {
	for _, c := range []struct {
		label, want string
		files       []string
	}{
		{"S01", "Serie · S01", []string{"Serie.S01E01.mkv", "Serie.S01E02.mkv", "Serie.S01E03.mkv"}},
		{"Complete", "Serie · Complete series", []string{"Serie.S01E01.mkv", "Serie.S01E02.mkv", "Serie.S01E03.mkv"}},
		{"S01", "Serie · S01E01-E02", []string{"Serie.S01E01.mkv", "Serie.S01E02.mkv"}}, // the third is not in it
	} {
		d := newCheckedDownload(t)
		told := d.told(t, dlclient.Builtin, true)
		keys := []model.EpisodeKey{{Season: 1, Episode: 1}, {Season: 1, Episode: 2}, {Season: 1, Episode: 3}}
		d.Store.UpdateSeries(2, func(s *model.Series) {
			for _, k := range keys[1:] {
				s.Seasons[0].Episodes = append(s.Seasons[0].Episodes, model.Episode{Season: k.Season, Number: k.Episode, Status: model.StatusImporting, DownloadHash: checkedHash})
			}
			s.Downloads[0].Episodes, s.Downloads[0].Label, s.Downloads[0].ReleaseTitle = keys, c.label, "Serie.S01.1080p.BluRay.x264-GRP"
		})
		for _, f := range c.files {
			touchSize(t, filepath.Join(d.dir, f), 1<<20)
		}
		if _, status, message := d.importNow(EpisodeRef(2, 1, 1)); status != model.StatusAvailable {
			t.Fatal(status, message)
		}
		if got := told(); len(got) != 1 || got[0].Title != c.want {
			t.Errorf("%s, %d files: %+v", c.label, len(c.files), got)
		}
		d.Close()
	}
}
