package app

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cinearr/internal/bt"
	"cinearr/internal/dlclient"
	"cinearr/internal/model"
)

// shareApp is an App whose integrated client seeds a film downloaded in
// dl, imported into the library by link (hard link) or by copy.
func shareApp(t *testing.T, link bool, dl, lib string) (a *App, hash, video, libFile string) {
	t.Helper()
	a = testApp(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	s := a.Store.Settings()
	s.LibraryPath = lib
	s.Client = dlclient.Settings{Kind: dlclient.Builtin, SavePath: dl, Port: port, RatioLimit: -1}
	if err := a.Store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	a.Downloader()
	t.Cleanup(a.Close)
	content := filepath.Join(dl, "Film.2001.1080p.BluRay")
	video = filepath.Join(content, "Film.2001.1080p.BluRay.mkv")
	write(t, video, make([]byte, 300_000))
	write(t, filepath.Join(content, "Film.nfo"), []byte("nfo"))
	data, err := bt.MakeTorrent(content, 32<<10, []string{"http://127.0.0.1:9/announce"})
	if err != nil {
		t.Fatal(err)
	}
	hash, err = a.Engine().AddTorrent(data, bt.AddOptions{SavePath: dl})
	if err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if st, _ := a.Engine().Get(hash); st.Done {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the torrent never finished its check")
		}
	}
	libFile = filepath.Join(lib, "Film (2001)", "Film (2001) [Bluray-1080p].mkv")
	if err := os.MkdirAll(filepath.Dir(libFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if link {
		if err := os.Link(video, libFile); err != nil {
			t.Skipf("no hard links here: %v", err)
		}
	} else {
		write(t, libFile, make([]byte, 300_000))
	}
	if err := a.Store.PutMovie(model.Movie{TmdbID: 1, Title: "Film", Status: model.StatusAvailable,
		File: &model.MovieFile{Path: libFile, TorrentHash: hash}}); err != nil {
		t.Fatal(err)
	}
	return a, hash, video, libFile
}

// With a hard link, the files of the torrent are those of the library: no
// space to free; deleting them stops the seeding and leaves the film.
func TestSharesLinked(t *testing.T) {
	dir := t.TempDir()
	a, hash, video, libFile := shareApp(t, true, filepath.Join(dir, "dl"), filepath.Join(dir, "Films"))
	sh, ok := a.Shares()[hash]
	if !ok || !sh.Linked || sh.Freeable != 3 || sh.Title != "Film" {
		t.Fatalf("share = %+v (only the .nfo is freed)", sh)
	}
	if err := a.RemoveTorrent(hash, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(video); !os.IsNotExist(err) {
		t.Error("the file of the torrent is still there")
	}
	if b, err := os.ReadFile(libFile); err != nil || len(b) != 300_000 {
		t.Errorf("the film of the library is gone: %v", err)
	}
	if _, ok := a.Engine().Get(hash); ok {
		t.Error("the torrent is still in the client")
	}
}

// With a copy, the files of the torrent take their own space.
func TestSharesCopy(t *testing.T) {
	dir := t.TempDir()
	a, hash, _, libFile := shareApp(t, false, filepath.Join(dir, "dl"), filepath.Join(dir, "Films"))
	if sh := a.Shares()[hash]; sh.Linked || sh.Freeable != 300_003 {
		t.Fatalf("share = %+v", sh)
	}
	if err := a.RemoveTorrent(hash, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(libFile); err != nil {
		t.Errorf("the film of the library is gone: %v", err)
	}
}

// No file of the library is deleted with the files of a torrent: not a
// file that is one of the library (download folder in the library), not
// a file of a library folder inside the download folder.
func TestRemoveKeepsTheLibrary(t *testing.T) {
	dir := t.TempDir()
	lib := filepath.Join(dir, "Films")
	// the download folder is the library folder: the file of the torrent
	// is the very file of the library
	a, hash, video, _ := shareApp(t, false, lib, lib)
	_ = a.Store.PutMovie(model.Movie{TmdbID: 2, Title: "Same", File: &model.MovieFile{Path: video}})
	if sh := a.Shares()[hash]; !sh.Linked {
		t.Errorf("share = %+v: the file of the library is not freeable", sh)
	}
	if err := a.RemoveTorrent(hash, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(video); err != nil {
		t.Errorf("a file of the library was deleted: %v", err)
	}
	other := filepath.Join(dir, "dl", "Films", "Other (2002)", "Other (2002).mkv")
	s := a.Store.Settings()
	s.LibraryPath = filepath.Join(dir, "dl", "Films")
	_ = a.Store.SaveSettings(s)
	keep := a.keeper()
	if !keep(other, filepath.Join(dir, "dl")) {
		t.Error("a file of a library folder inside the download folder is not protected")
	}
	if keep(filepath.Join(dir, "dl", "Release", "x.mkv"), filepath.Join(dir, "dl")) {
		t.Error("a file of the download folder is protected")
	}
}
