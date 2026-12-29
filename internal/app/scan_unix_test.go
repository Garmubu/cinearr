//go:build !windows

package app

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"cinearr/internal/model"
)

// TestScanSeriesReadsFirst: the library is not held while the scan reads the episodes on
// the disk, and what happens to one of them meanwhile is kept.
func TestScanSeriesReadsFirst(t *testing.T) {
	a := newLibrary(t)
	root := a.Store.Settings().SeriesPath
	// the scan waits for the content of the second episode until something writes it
	p := filepath.Join(root, "Twin Peaks (1990)", "Season 02", "Twin Peaks - S02E02.mkv")
	if err := syscall.Mkfifo(p, 0o644); err != nil {
		t.Fatal(err)
	}
	touch(t, filepath.Join(root, "Twin Peaks (1990)", "Season 02", "Twin Peaks - S02E01.fr.srt"))
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		a.scanSeries(context.Background(), root, nil, &ScanReport{})
	}()
	time.Sleep(200 * time.Millisecond)

	updated := make(chan struct{})
	go func() {
		defer close(updated)
		a.Store.UpdateSeries(1920, func(s *model.Series) {
			e := s.Episode(2, 2)
			e.DownloadHash, e.Status = "AA", model.StatusDownloading
		})
	}()
	held := false
	select {
	case <-updated:
	case <-time.After(5 * time.Second):
		held = true
	}
	f, err := os.OpenFile(p, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	<-ended
	_ = f.Close()
	if held {
		t.Fatal("the library is held while the disk is read")
	}
	s, _ := a.Store.Series(1920)
	if e := s.Episode(2, 2); e.File != nil || e.DownloadHash != "AA" || e.Status != model.StatusDownloading {
		t.Errorf("the episode that is being downloaded: %+v", e)
	}
	if e := s.Episode(2, 1); e.File == nil || len(e.Subtitles) != 1 {
		t.Errorf("the other episode: %+v", e)
	}
}
