package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cinearr/internal/dlclient"
	"cinearr/internal/subtitles"
)

// A copy that would leave less than the minimum free space is refused
// before writing anything; a hard link needs no space.
func TestImportFreeSpace(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "dl", "Film.mkv")
	touch(t, src)
	lib := filepath.Join(dir, "lib")
	if err := os.MkdirAll(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	a := testApp(t)
	huge := int64(1) << 62
	err := a.transfer(video{path: src}, filepath.Join(lib, "a.mkv"), "copy", huge)
	if err == nil || !strings.Contains(err.Error(), "free space") {
		t.Fatalf("copy with no room: %v", err)
	}
	if _, err := os.Stat(filepath.Join(lib, "a.mkv.partial")); !os.IsNotExist(err) {
		t.Fatal("partial file left")
	}
	if err := a.transfer(video{path: src}, filepath.Join(lib, "b.mkv"), "copy", 100<<20); err != nil {
		t.Fatalf("normal copy: %v", err)
	}
	if err := a.transfer(video{path: src}, filepath.Join(lib, "c.mkv"), "hardlink", huge); err != nil {
		t.Fatalf("hard link checked for space: %v", err)
	}
	if usableSpace(lib, 0) <= 0 || usableSpace(lib, 1<<40) != 1 || usableSpace("", 100) != 0 {
		t.Fatal("usableSpace")
	}
}

// Extensions refused by the user stop the import of a download.
func TestScanDownloadRejected(t *testing.T) {
	dir := t.TempDir()
	touch(t, filepath.Join(dir, "Film", "Film.mkv"))
	touch(t, filepath.Join(dir, "Film", "Visit.url"))
	content := filepath.Join(dir, "Film")
	a := testApp(t)
	scan := func() ([]video, string, error) {
		return a.scanDownload(context.Background(), dlclient.Torrent{}, content, filesOf(t, content), 0)
	}
	if vs, problem, err := scan(); err != nil || problem != "" || len(vs) != 1 {
		t.Fatalf("without the setting: %v %q %v", vs, problem, err)
	}
	s := a.Store.Settings()
	s.RejectedExtensions = []string{".url"}
	if err := a.Store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	if _, problem, err := scan(); err != nil || !strings.Contains(problem, "Visit.url") {
		t.Fatalf("refused extension imported: %q %v", problem, err)
	}
}

// A language code coming from a provider or a request can never place a
// subtitle outside the folder of the video.
func TestSubtitleLanguageTraversal(t *testing.T) {
	a := testApp(t)
	dir := t.TempDir()
	video := filepath.Join(dir, "Films", "Film (2020)", "Film (2020).mkv")
	touch(t, video)
	srt := []byte("1\n00:00:01,000 --> 00:00:02,000\nHi\n")
	for _, lang := range []string{"../../../evil", `..\..\evil`, "fr/../../evil"} {
		if _, err := a.writeSubtitle(subtitles.Video{Path: video}, srt, "x.srt", lang, false, false, false); err == nil {
			t.Errorf("language %q accepted", lang)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("file written outside the film folder: %v", entries)
	}
	sf, err := a.writeSubtitle(subtitles.Video{Path: video}, srt, "x.srt", "PT_br", false, false, false)
	if err != nil || filepath.Base(sf.Path) != "Film (2020).pt-br.srt" {
		t.Fatalf("%+v %v", sf, err)
	}
}
