package player

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cinearr/internal/player/mpvipc"
)

// The files that open others: with the real player, like TestInstalledPlayer.

// namesAddress are the contents that make a player open the address %s.
var namesAddress = map[string]string{
	"list.m3u":   "#EXTM3U\n#EXTINF:3,Film\n%s/film.mp4\n",
	"list.mkv":   "#EXTM3U\n#EXTINF:3,Film\n%s/film.mp4\n",
	"list.pls":   "[playlist]\nNumberOfEntries=1\nFile1=%s/film.mp4\nVersion=2\n",
	"hls.m3u8":   "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXTINF:1.0,\n%s/a0.ts\n#EXT-X-ENDLIST\n",
	"hls.mp4":    "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXTINF:1.0,\n%s/a0.ts\n#EXT-X-ENDLIST\n",
	"asx.mkv":    "<ASX version=\"3.0\"><Entry><Ref href=\"%s/film.mp4\"/></Entry></ASX>",
	"edl.mkv":    "# mpv EDL v0\n%s/film.mp4\n",
	"concat.mkv": "ffconcat version 1.0\nfile '%s/film.mp4'\n",
	"cue.mkv":    "FILE \"%s/film.mp4\" MP3\n  TRACK 01 AUDIO\n    INDEX 01 00:00:00\n",
	"url.mkv":    "[InternetShortcut]\nURL=%s/film.mp4\n",
	"ref.mkv":    "[Reference]\nRef1=%s/film.mp4\n",
	"dash.mpd": `<?xml version="1.0"?><MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT3S" profiles="urn:mpeg:dash:profile:isoff-main:2011">` +
		`<Period><AdaptationSet mimeType="video/mp4"><Representation id="1" bandwidth="1000"><BaseURL>%s/film.mp4</BaseURL></Representation></AdaptationSet></Period></MPD>`,
}

// TestInstalledPlayerAddresses: no address named by the file, nor by a
// subtitle beside it, is asked for.
func TestInstalledPlayerAddresses(t *testing.T) {
	exe := os.Getenv("CINEARR_TEST_PLAYER")
	if exe == "" {
		t.Skip("CINEARR_TEST_PLAYER not set")
	}
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		http.NotFound(w, r)
	}))
	defer srv.Close()
	dir := t.TempDir()
	// requests counts those made while the player opens file
	requests := func(file string, o Options, more ...string) int32 {
		o.Title, o.DataDir = "Film", dir
		args := Args(exe, file, o)
		// no window, and a few pictures when there is something to show
		args = slices.Insert(args, len(args)-2, append([]string{"--vo=null", "--ao=null", "--force-window=no", "--frames=3"}, more...)...)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		asked.Store(0)
		cmd := exec.CommandContext(ctx, exe, args...)
		_ = cmd.Run() // it ends with an error when nothing plays
		if ctx.Err() != nil {
			t.Errorf("%s: the player did not end", filepath.Base(file))
		}
		return asked.Load()
	}
	for name, content := range namesAddress {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(fmt.Sprintf(content, srv.URL)), 0o644); err != nil {
			t.Fatal(err)
		}
		if n := requests(p, Options{}); n != 0 {
			t.Errorf("%s: %d requests", name, n)
		}
	}
	film := filepath.Join("..", "mediainfo", "testdata", "formats", "film.mkv")
	for _, name := range []string{"list.mkv", "hls.mp4", "concat.mkv"} {
		sub := filepath.Join(dir, name+".fr.srt")
		_ = os.WriteFile(sub, []byte(fmt.Sprintf(namesAddress[name], srv.URL)), 0o644)
		if n := requests(film, Options{Subtitles: []string{sub}}); n != 0 {
			t.Errorf("%s as a subtitle: %d requests", name, n)
		}
	}
	// the same files are followed without the options: the server counts well
	followed := 0
	for _, name := range []string{"list.m3u", "list.pls", "hls.m3u8", "edl.mkv"} {
		if requests(filepath.Join(dir, name), Options{}, "--access-references=yes") > 0 {
			followed++
		}
	}
	if followed == 0 {
		t.Error("no file is followed without the options: this test proves nothing")
	}
	t.Logf("followed without the options: %d of 4", followed)
}

// opened starts the player on file and connects to it.
func opened(t *testing.T, exe, folder string, args []string, address string) (c *mpvipc.Conn, wait func()) {
	t.Helper()
	cmd := exec.Command(exe, args...)
	cmd.Dir = folder
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	c, err := mpvipc.Dial(ctx, address)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { _ = cmd.Wait(); close(ended) }()
	t.Cleanup(func() { c.Close(); _ = cmd.Process.Kill(); <-ended })
	return c, func() {
		t.Helper()
		select {
		case <-ended:
		case <-time.After(20 * time.Second):
			t.Fatal("the player did not end")
		}
	}
}

// property waits until the property name satisfies ok.
func property[T any](t *testing.T, c *mpvipc.Conn, name string, ok func(T) bool) (v T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		var got T
		if c.Get(ctx, name, &got) == nil {
			if v = got; ok(v) {
				return v
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s: %v", name, v)
	return v
}

type mpvTrack struct {
	ID       int
	Type     string
	Codec    string
	External bool
}

// TestInstalledPlayerFiles: a film in MKV and in MP4 plays with its subtitles
// in every format, those added during the film included.
func TestInstalledPlayerFiles(t *testing.T) {
	exe := os.Getenv("CINEARR_TEST_PLAYER")
	if exe == "" {
		t.Skip("CINEARR_TEST_PLAYER not set")
	}
	for _, ext := range []string{".mkv", ".mp4"} {
		t.Run(ext, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "Film d’été")
			copyTo := func(name, from string) string {
				b, err := os.ReadFile(from)
				if err == nil {
					_ = os.MkdirAll(dir, 0o755)
					err = os.WriteFile(filepath.Join(dir, name), b, 0o644)
				}
				if err != nil {
					t.Fatal(err)
				}
				return filepath.Join(dir, name)
			}
			film := copyTo("Film"+ext, "../mediainfo/testdata/formats/film"+ext)
			idx := copyTo("Film.idx", "testdata/vobsub/Film.idx")
			copyTo("Film.sub", "testdata/vobsub/Film.sub")
			srt, ass, added := filepath.Join(dir, "Film.fr.srt"), filepath.Join(dir, "Film.en.ass"), filepath.Join(dir, "autre.srt")
			_ = os.WriteFile(srt, []byte("1\n00:00:00,000 --> 00:01:00,000\nBonjour\n"), 0o644)
			_ = os.WriteFile(added, []byte("1\n00:00:00,000 --> 00:01:00,000\nEncore\n"), 0o644)
			_ = os.WriteFile(ass, []byte("[Script Info]\nScriptType: v4.00+\n\n[V4+ Styles]\nFormat: Name, Fontname, Fontsize\nStyle: Default,Arial,20\n\n"+
				"[Events]\nFormat: Layer, Start, End, Style, Text\nDialogue: 0,0:00:00.00,0:01:00.00,Default,Hello\n"), 0o644)

			o := Options{Title: "Film", DataDir: filepath.Join(dir, "data"), Subtitles: []string{srt, ass, idx}, ChooseSubtitle: true, Subtitle: ass, IPC: mpvipc.RandomAddress()}
			args := Args(exe, film, o)
			args = slices.Insert(args, len(args)-2, "--pause", "--keep-open=yes")
			_ = os.MkdirAll(o.DataDir, 0o755)
			c, _ := opened(t, exe, o.DataDir, args, o.IPC)
			if w := property(t, c, "video-params/w", func(w float64) bool { return w > 0 }); w < 16 {
				t.Errorf("picture of %v pixels", w)
			}
			subs := func(tracks []mpvTrack) (codecs []string) {
				for _, x := range tracks {
					if x.Type == "sub" && x.External {
						codecs = append(codecs, x.Codec)
					}
				}
				slices.Sort(codecs)
				return codecs
			}
			want := []string{"ass", "dvd_subtitle", "subrip"}
			tracks := property(t, c, "track-list", func(l []mpvTrack) bool { return slices.Equal(subs(l), want) })
			property(t, c, "current-tracks/sub/codec", func(s string) bool { return s == "ass" }) // the one chosen in Cinearr
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			for _, x := range tracks {
				if x.Type != "sub" {
					continue
				}
				if _, err := c.Command(ctx, "set_property", "sid", x.ID); err != nil {
					t.Fatal(err)
				}
				property(t, c, "current-tracks/sub/id", func(id float64) bool { return int(id) == x.ID })
			}
			if _, err := c.Command(ctx, "sub-add", added); err != nil {
				t.Errorf("a subtitle added during the film: %v", err)
			}
			property(t, c, "current-tracks/sub/external-filename", func(p string) bool { return p == added })
		})
	}
}

// TestInstalledPlayerResume: a film stopped with an older Cinearr, which
// started the player from its folder, goes on where it was.
func TestInstalledPlayerResume(t *testing.T) {
	exe := os.Getenv("CINEARR_TEST_PLAYER")
	if exe == "" {
		t.Skip("CINEARR_TEST_PLAYER not set")
	}
	b, err := os.ReadFile("../app/testdata/film.mkv") // four minutes
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	film := filepath.Join(dir, "Film.mkv")
	_ = os.WriteFile(film, b, 0o644)
	start := func(folder string, old bool) (*mpvipc.Conn, func()) {
		o := Options{Title: "Film", DataDir: filepath.Join(dir, "data"), Resume: true, IPC: mpvipc.RandomAddress()}
		args := Args(exe, film, o)
		if old {
			args = slices.DeleteFunc(args, func(a string) bool {
				return a == "--access-references=no" || a == "--ytdl=no" || strings.HasPrefix(a, "--screenshot-directory=")
			})
		}
		return opened(t, exe, folder, slices.Insert(args, len(args)-2, "--pause"), o.IPC)
	}
	c, wait := start(dir, true)
	property(t, c, "duration", func(d float64) bool { return d > 200 })
	property(t, c, "time-pos", func(p float64) bool { return p >= 0 }) // no seek before the first picture
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := c.Command(ctx, "seek", 100, "absolute", "exact"); err != nil {
		t.Fatal(err)
	}
	property(t, c, "time-pos", func(p float64) bool { return p > 99 })
	_, _ = c.Command(ctx, "quit")
	wait()
	c, _ = start(filepath.Join(dir, "data"), false)
	property(t, c, "time-pos", func(p float64) bool { return p > 99 && p < 102 })
}
