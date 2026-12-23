package crossseed

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cinearr/internal/bt"
)

func meta(files ...bt.FileEntry) *bt.Meta { return &bt.Meta{Files: files} }

func TestMatch(t *testing.T) {
	src := []File{{"Film.2010.1080p.BluRay-GRP/Film.mkv", 4_000_000_000}, {"Film.2010.1080p.BluRay-GRP/Subs/fr.srt", 30_000}}
	for _, c := range []struct {
		name    string
		m       *bt.Meta
		ok      bool
		renamed bool
	}{
		{"identical", meta(bt.FileEntry{Path: "Film.2010.1080p.BluRay-GRP/Film.mkv", Length: 4_000_000_000}, bt.FileEntry{Path: "Film.2010.1080p.BluRay-GRP/Subs/fr.srt", Length: 30_000}), true, false},
		{"other order", meta(bt.FileEntry{Path: "Film.2010.1080p.BluRay-GRP/Subs/fr.srt", Length: 30_000}, bt.FileEntry{Path: "Film.2010.1080p.BluRay-GRP/Film.mkv", Length: 4_000_000_000}), true, false},
		{"other folder name", meta(bt.FileEntry{Path: "Film 2010 1080p/Film.mkv", Length: 4_000_000_000}, bt.FileEntry{Path: "Film 2010 1080p/Subs/fr.srt", Length: 30_000}), true, true},
		{"padding files", meta(bt.FileEntry{Path: "Film.2010.1080p.BluRay-GRP/Film.mkv", Length: 4_000_000_000}, bt.FileEntry{Path: ".pad/12", Length: 12, Pad: true},
			bt.FileEntry{Path: "Film.2010.1080p.BluRay-GRP/Subs/fr.srt", Length: 30_000}), true, false},
		{"other size", meta(bt.FileEntry{Path: "Film.2010.1080p.BluRay-GRP/Film.mkv", Length: 4_000_000_001}, bt.FileEntry{Path: "Film.2010.1080p.BluRay-GRP/Subs/fr.srt", Length: 29_999}), false, false},
		{"other file name", meta(bt.FileEntry{Path: "Film.2010.1080p.BluRay-GRP/Film.mkv", Length: 4_000_000_000}, bt.FileEntry{Path: "Film.2010.1080p.BluRay-GRP/Subs/en.srt", Length: 30_000}), false, false},
		{"one file more", meta(bt.FileEntry{Path: "Film.2010.1080p.BluRay-GRP/Film.mkv", Length: 4_000_000_000}, bt.FileEntry{Path: "Film.2010.1080p.BluRay-GRP/Subs/fr.srt", Length: 30_000},
			bt.FileEntry{Path: "Film.2010.1080p.BluRay-GRP/info.nfo", Length: 0}), false, false},
		{"single file", meta(bt.FileEntry{Path: "Film.mkv", Length: 4_000_030_000}), false, false},
		{"nested otherwise", meta(bt.FileEntry{Path: "Film.2010.1080p.BluRay-GRP/Film/Film.mkv", Length: 4_000_000_000}, bt.FileEntry{Path: "Film.2010.1080p.BluRay-GRP/Subs/fr.srt", Length: 30_000}), false, false},
	} {
		r := Match(src, c.m)
		if r.OK != c.ok || r.Renamed() != c.renamed {
			t.Errorf("%s: %+v", c.name, r)
		}
	}
	// a single file, renamed; the source pads of an older client are left out
	one := []File{{"Film.2010.mkv", 700}, {"_____padding_file_0_if you see this", 300}}
	if r := Match(one, meta(bt.FileEntry{Path: "Film (2010).mkv", Length: 700})); !r.Renamed() || r.Root != "Film (2010).mkv" {
		t.Errorf("single renamed: %+v", r)
	}
	if Size(one) != 700 {
		t.Errorf("size %d", Size(one))
	}
	links := Links(src, meta(bt.FileEntry{Path: "Film 2010/Film.mkv", Length: 4_000_000_000}, bt.FileEntry{Path: ".pad/1", Pad: true}, bt.FileEntry{Path: "Film 2010/Subs/fr.srt", Length: 30_000}))
	if len(links) != 2 || links[0] != [2]string{"Film 2010/Film.mkv", "Film.2010.1080p.BluRay-GRP/Film.mkv"} || links[1][1] != "Film.2010.1080p.BluRay-GRP/Subs/fr.srt" {
		t.Errorf("links %v", links)
	}
	if l := Links(one, meta(bt.FileEntry{Path: "Film (2010).mkv", Length: 700})); len(l) != 1 || l[0] != [2]string{"Film (2010).mkv", "Film.2010.mkv"} {
		t.Errorf("single links %v", l)
	}
}

// Nothing is written before Save; the searches are not made again before
// 30 days; the catch-up stops at 50 sources a day.
func TestState(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.MarkSearched("abc", "xthor", now)
	if _, err := os.Stat(filepath.Join(dir, FileName)); err == nil {
		t.Fatal("file written before Save")
	}
	s.Add(Seed{Hash: "H1", Source: "ABC", IndexerID: "xthor", Movie: 27205, Added: now})
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !s2.Has("h1") || len(s2.Seeds()) != 1 || !s2.Searched("ABC", "xthor", now.Add(29*24*time.Hour)) || s2.Searched("ABC", "xthor", now.Add(31*24*time.Hour)) {
		t.Fatalf("state %+v", s2.Seeds())
	}
	if _, ok := s2.Remove("H1"); !ok || s2.Has("H1") {
		t.Fatal("not removed")
	}
	if n := s2.TakeBackfill(30, now); n != 30 {
		t.Fatal(n)
	}
	if n := s2.TakeBackfill(30, now); n != 20 {
		t.Fatal(n)
	}
	if n := s2.TakeBackfill(30, now); n != 0 {
		t.Fatal(n)
	}
	if n := s2.TakeBackfill(30, now.Add(24*time.Hour)); n != 30 {
		t.Fatal(n)
	}
}

func TestLimiter(t *testing.T) {
	l := &Limiter{Every: 50 * time.Millisecond}
	ctx := context.Background()
	start := time.Now()
	for i := 0; i < 3; i++ {
		_ = l.Wait(ctx, "a")
	}
	_ = l.Wait(ctx, "b") // another indexer does not wait for the first
	if d := time.Since(start); d < 100*time.Millisecond || d > 140*time.Millisecond {
		t.Errorf("waited %v", d)
	}
}

// The reports are bounded, the most recent first, and read again as saved.
func TestReports(t *testing.T) {
	dir := t.TempDir()
	r, err := OpenReports(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ReportsFile)); err == nil {
		t.Fatal("file made without a search")
	}
	for i := range KeptReports + 5 {
		r.Add(Report{Movie: i + 1, Source: fmt.Sprint(i), Trackers: []TrackerReport{{IndexerID: "a", Outcome: Failed}, {IndexerID: "b", Outcome: Added}}})
	}
	r.Merge(Report{Source: "100", Trackers: []TrackerReport{{IndexerID: "a", Outcome: NoResult}}})
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	if r, err = OpenReports(dir); err != nil {
		t.Fatal(err)
	}
	l := r.List()
	if len(l) != KeptReports || l[0].Movie != 101 || l[1].Movie != KeptReports+5 || l[len(l)-1].Movie != 6 {
		t.Fatalf("%d reports, %+v", len(l), l[0])
	}
	if tr := l[0].Trackers; len(tr) != 2 || tr[0].Outcome != NoResult || tr[1].Outcome != Added {
		t.Fatalf("merged %+v", tr)
	}
}

// A search that keeps failing is made again later and later, never before
// the end of the pause of its site.
func TestRetryPeriods(t *testing.T) {
	r, _ := OpenReports(t.TempDir())
	now := time.Now()
	last := time.Duration(0)
	for i := range 8 {
		at := r.Retry(Retry{Source: "ab", IndexerID: "x"}, now, time.Time{})
		d := at.Sub(now)
		if d < time.Hour || d > 24*time.Hour || d < last {
			t.Fatalf("attempt %d after %s", i, d)
		}
		last = d
	}
	if at := r.Retry(Retry{Source: "AB", IndexerID: "x"}, now, now.Add(48*time.Hour)); !at.Equal(now.Add(48 * time.Hour)) {
		t.Fatalf("before the end of the pause: %s", at)
	}
	if len(r.Retries()) != 1 || !r.Retrying("AB", "x") {
		t.Fatalf("%+v", r.Retries())
	}
	r.Forget("ab", "")
	if r.Retrying("ab", "x") {
		t.Fatal("not forgotten")
	}
}
