package app

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cinearr/internal/auth"
	"cinearr/internal/crossseed"
	"cinearr/internal/dlclient"
	"cinearr/internal/model"
	"cinearr/internal/safefile"
	"cinearr/internal/store"
)

// startOn starts what Cinearr is made of on the data folder dir, with the
// integrated client, as a server does.
func startOn(t *testing.T, dir string) (a *App, account *auth.Manager) {
	t.Helper()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if account, err = auth.Open(dir); err != nil {
		t.Fatal(err)
	}
	a = New(st, log.New(io.Discard, "", 0))
	t.Cleanup(a.Close)
	for _, rc := range st.Recovered() {
		a.ReportRecovery(&rc)
	}
	a.ReportRecovery(account.Recovered)
	a.Downloader()
	a.crossState()
	a.crossReports()
	return a, account
}

// aboutFile reports an event about a data file, not about a film or a series.
func aboutFile(h model.HistoryEvent) bool {
	return h.Kind == "warning" && h.TmdbID == 0 && h.SeriesID == 0
}

// contents is what the user has in Cinearr, one line for each thing.
func contents(t *testing.T, a *App, account *auth.Manager) (list []string) {
	t.Helper()
	s := a.Store.Settings()
	list = append(list, "settings "+s.LibraryPath+" "+s.TMDBKey)
	for _, m := range a.Store.Movies() {
		list = append(list, "film "+m.Title)
	}
	for _, x := range a.Store.AllSeries() {
		list = append(list, "series "+x.Title)
	}
	for _, b := range a.Store.Blocklist() {
		list = append(list, "refused "+b.Title)
	}
	for _, h := range a.Store.History() {
		if !aboutFile(h) {
			list = append(list, "event "+h.Message)
		}
	}
	list = append(list, "list "+strings.Join(a.Store.ListState("l").Seen, " "))
	st, _ := account.Account()
	list = append(list, "account "+st.Username)
	for _, x := range a.Engine().List() {
		list = append(list, "torrent "+x.Name)
	}
	for _, x := range a.crossState().Seeds() {
		list = append(list, "cross-seed "+x.Name)
	}
	for _, r := range a.crossReports().List() {
		list = append(list, "report "+r.Title)
	}
	return list
}

// TestPowerCut: each important file, emptied then cut in half, is replaced by its
// previous version when Cinearr starts, and the history tells it. Nothing is lost.
func TestPowerCut(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "data-0.9.0_5"))); err != nil {
		t.Fatal(err)
	}
	a, account := startOn(t, dir) // the files of an earlier version have no previous one yet
	s := a.Store.Settings()
	s.Client = dlclient.Settings{Kind: dlclient.Builtin, SavePath: filepath.Join(dir, "downloads"), Port: freePort(), NoDHT: true, NoUTP: true, NoPortMap: true}
	s.SetupDone, s.LibraryPath, s.TMDBKey = true, "/films", "my key"
	if err := account.Change("", "jean", "a long password", ""); err != nil {
		t.Fatal(err)
	}
	a.crossReports().Add(crossseed.Report{Title: "A film", Source: "A"})
	for range 2 { // a version, then the next one
		if err := a.Store.SaveSettings(s); err != nil {
			t.Fatal(err)
		}
		if err := a.Store.SetListState("l", model.ListState{Seen: []string{"1", "2"}}); err != nil {
			t.Fatal(err)
		}
		a.saveCrossReports(a.crossReports())
	}
	a.Downloader()
	a.Close()

	a, account = startOn(t, dir)
	want := contents(t, a, account)
	a.Close()
	for _, kind := range []string{"settings", "film", "series", "refused", "event", "list", "account", "torrent", "cross-seed", "report"} {
		if !slices.ContainsFunc(want, func(l string) bool { return strings.HasPrefix(l, kind+" ") }) {
			t.Fatalf("no %s in %q", kind, want)
		}
	}

	for _, name := range []string{"settings.json", "library.json", "series.json", "blocklist.json", "history.json", "lists.json", auth.File,
		"torrents/state.json", crossseed.FileName, crossseed.ReportsFile} {
		for _, damage := range []string{"emptied", "cut in half"} {
			t.Run(name+" "+damage, func(t *testing.T) {
				here := filepath.Join(t.TempDir(), "data")
				if err := os.CopyFS(here, os.DirFS(dir)); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(here, filepath.FromSlash(name))
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if b = b[:len(b)/2]; damage == "emptied" {
					b = nil
				}
				if err := os.WriteFile(path, b, 0o600); err != nil {
					t.Fatal(err)
				}
				for start := range 2 {
					a, account := startOn(t, here)
					got := contents(t, a, account)
					a.Close()
					if !slices.Equal(got, want) {
						t.Errorf("start %d: %q,\nwant %q", start+1, got, want)
					}
					told := slices.DeleteFunc(a.Store.History(), func(h model.HistoryEvent) bool { return !aboutFile(h) })
					if len(told) != 1 || !strings.HasPrefix(told[0].Message, name+" could not be read: its previous version is used (damaged file kept as ") {
						t.Errorf("start %d, history: %+v", start+1, told)
					}
				}
				if aside, _ := filepath.Glob(path + safefile.Aside + "*"); len(aside) != 1 {
					t.Errorf("set aside: %v", aside)
				} else if kept, _ := os.ReadFile(aside[0]); string(kept) != string(b) {
					t.Errorf("set aside: %q", kept)
				}
			})
		}
	}
}
