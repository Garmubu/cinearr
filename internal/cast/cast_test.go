package cast_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	"cinearr/internal/cast"
	"cinearr/internal/cast/casttest"
	"cinearr/internal/diag"
	"cinearr/internal/mediainfo"
)

// next to a television: the network of the tests until the end of the test.
func nextTo(t *testing.T, tv *casttest.Television) *casttest.Television {
	t.Helper()
	if err := tv.Start(); err != nil {
		t.Fatal(err)
	}
	old := cast.System
	cast.System = tv.Network()
	t.Cleanup(func() { cast.System = old; tv.Off() })
	return tv
}

// search does not wait for the devices that take their time.
func search(t *testing.T) (list []cast.Device) {
	t.Helper()
	for try := 0; len(list) == 0 && try < 5; try++ {
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(200*time.Millisecond, cancel)
		if err := cast.Search(ctx, func(d cast.Device) { list = append(list, d) }); err != nil {
			t.Fatal(err)
		}
	}
	if len(list) == 0 {
		t.Fatal("no device found")
	}
	return list
}

var content = bytes.Repeat([]byte("the film "), 9000)

func film(t *testing.T, f mediainfo.Format) cast.Video {
	t.Helper()
	p := filepath.Join(t.TempDir(), "Film.mkv")
	if err := os.WriteFile(p, content, 0o644); err != nil {
		t.Fatal(err)
	}
	return cast.Video{Path: p, Title: `Tom & "Jerry" <1>`, Format: f}
}

var usual = mediainfo.Format{Container: "Matroska", Video: "H.264", Audio: "AAC", Duration: 5400}

// until asks for the status until it is the one wanted, or an error.
func until(t *testing.T, p *cast.Playback, done func(cast.Status) bool) (cast.Status, error) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		st, err := p.Status(t.Context())
		if err != nil || done(st) {
			return st, err
		}
		if time.Now().After(deadline) {
			t.Fatalf("status %+v", st)
		}
	}
}

func is(s cast.State) func(cast.Status) bool {
	return func(st cast.Status) bool { return st.State == s && (s != cast.Playing || st.Position > 0) }
}

// TestSearch: only what plays videos on the local network is a device.
func TestSearch(t *testing.T) {
	nextTo(t, &casttest.Television{})
	list := search(t)
	if len(list) != 1 || list[0].ID != "uuid:tv" || list[0].Name != "Salon & co" || list[0].Model != "Maker TV 1" {
		t.Errorf("devices: %+v", list)
	}
	cast.System.Addresses = func() ([]netip.Addr, []net.Interface, error) { return nil, nil, nil }
	if err := cast.Search(t.Context(), nil); !errors.Is(err, cast.ErrNoNetwork) {
		t.Errorf("without a network: %v", err)
	}
}

// TestPlay: the television is given the video and its subtitle, and the remote control
// works.
func TestPlay(t *testing.T) {
	tv := nextTo(t, &casttest.Television{Speed: 60, Loudest: 50, Types: "http-get:*:video/mp4:*,http-get:*:video/x-mkv:DLNA.ORG_PN=MKV"})
	v := film(t, usual)
	v.Subtitle = &cast.Subtitle{Text: []byte("1\n00:00:01,000 --> 00:00:02,000\nÉlan\n"), Ext: ".srt", Delay: time.Second, Language: "fr"}
	p, err := search(t)[0].Play(t.Context(), v)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	st, err := until(t, p, func(s cast.Status) bool { return is(cast.Playing)(s) && s.Volume >= 0 })
	if err != nil || st.Duration != 5400 || st.Volume != 20 {
		t.Fatalf("status %+v, %v", st, err)
	}
	uri, didl, read, answer, subtitle := tv.Given()
	if !bytes.Equal(read, content) || answer.Get("Content-Type") != "video/x-mkv" || answer.Get("Content-Range") == "" ||
		!strings.Contains(answer.Get("contentFeatures.dlna.org"), "DLNA.ORG_OP=01") || !strings.HasSuffix(uri, "/video.mkv") {
		t.Errorf("%s: %d bytes read, %v", uri, len(read), answer)
	}
	if subtitle != "\uFEFF1\r\n00:00:02,000 --> 00:00:03,000\r\nÉlan\r\n\r\n" {
		t.Errorf("subtitle: %q", subtitle)
	}
	for _, want := range []string{`<dc:title>Tom &amp; &#34;Jerry&#34; &lt;1&gt;</dc:title>`, `duration="1:30:00.000"`, "http-get:*:video/x-mkv:DLNA.ORG_OP=01", uri} {
		if !strings.Contains(didl, want) {
			t.Errorf("%q is not in %s", want, didl)
		}
	}

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(p.Pause(t.Context()))
	if _, err := until(t, p, is(cast.Paused)); err != nil {
		t.Fatal(err)
	}
	must(p.Seek(t.Context(), 3661.7))
	if st, _ := until(t, p, is(cast.Paused)); st.Position != 3661 {
		t.Errorf("position %v", st.Position)
	}
	must(p.Volume(t.Context(), 70))
	if _, _, v := tv.Shows(); v != 35 {
		t.Errorf("volume %d", v)
	}
	if st, err := p.Status(t.Context()); err != nil || st.Volume != 70 {
		t.Errorf("just after: %+v, %v", st, err)
	}
	must(p.Resume(t.Context()))
	if _, err := until(t, p, func(s cast.Status) bool { return s.State == cast.Playing && s.Position > 3661 && s.Volume == 70 }); err != nil {
		t.Fatal(err)
	}
	must(p.Stop(t.Context()))
	if st, err := until(t, p, is(cast.Ended)); err != nil || st.Position < 3661 {
		t.Errorf("stopped: %+v, %v", st, err)
	}
	if got, want := tv.Actions(), []string{"SetAVTransportURI", "Play", "Pause", "Seek 1:01:01", "SetVolume 35", "Play", "Stop"}; !slices.Equal(got, want) {
		t.Errorf("actions: %q", got)
	}
	p.Close()
	if r, err := http.Get(uri); err == nil {
		r.Body.Close()
		t.Error("the server still answers after the end")
	}
}

// TestEnd: a video ends by itself, with the remote control of the television, or when
// another one takes its place there.
func TestEnd(t *testing.T) {
	for name, end := range map[string]func(*casttest.Television){
		"to its end":              func(tv *casttest.Television) { tv.Do(func() { tv.Speed = 1e6 }) },
		"with the remote control": func(tv *casttest.Television) { tv.Press("NO_MEDIA_PRESENT") },
		"another video":           func(tv *casttest.Television) { tv.Take("http://192.168.1.2/other.mp4") },
	} {
		t.Run(name, func(t *testing.T) {
			tv := nextTo(t, &casttest.Television{Speed: 100})
			p, err := search(t)[0].Play(t.Context(), film(t, usual))
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			if _, err := until(t, p, is(cast.Playing)); err != nil {
				t.Fatal(err)
			}
			end(tv)
			if _, err := until(t, p, is(cast.Ended)); err != nil {
				t.Error(err)
			}
		})
	}
}

// TestSwitchedOff: a television that is switched off during the film is lost, after a
// while without an answer.
func TestSwitchedOff(t *testing.T) {
	tv := nextTo(t, &casttest.Television{Speed: 100})
	d := search(t)[0]
	p, err := d.Play(t.Context(), film(t, usual))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err := until(t, p, is(cast.Playing)); err != nil {
		t.Fatal(err)
	}
	tv.Off()
	begun := time.Now()
	if _, err := until(t, p, func(cast.Status) bool { return false }); !errors.Is(err, cast.ErrLost) || time.Since(begun) < 200*time.Millisecond {
		t.Errorf("after %v: %v", time.Since(begun), err)
	}
	if _, err := d.Play(t.Context(), film(t, usual)); !errors.Is(err, cast.ErrLost) {
		t.Errorf("a new video: %v", err)
	}
}

// TestNotPlayed: the reason of a video that does not start.
func TestNotPlayed(t *testing.T) {
	refuse := func(action string, code int) map[string]int { return map[string]int{action: code} }
	dts := usual
	dts.Audio = "DTS"
	mp4 := "http-get:*:video/mp4:*,http-get:*:audio/mpeg:*"
	for _, c := range []struct {
		name string
		tv   *casttest.Television
		f    mediainfo.Format
		want error
	}{
		{"a wall between them", &casttest.Television{Deaf: true}, usual, cast.ErrNotAsked},
		{"an address that is not found", &casttest.Television{Refuse: refuse("SetAVTransportURI", 716)}, usual, cast.ErrNotAsked},
		{"no right to", &casttest.Television{Refuse: refuse("SetAVTransportURI", 501)}, usual, cast.ErrRefused},
		{"no right to, without a word", &casttest.Television{Refuse: refuse("SetAVTransportURI", 403)}, usual, cast.ErrRefused},
		{"a type refused", &casttest.Television{Refuse: refuse("SetAVTransportURI", 714)}, usual, cast.NotRead{Part: "container", Name: "Matroska", Sure: true}},
		{"a type that it does not announce", &casttest.Television{Unable: true, Types: mp4}, usual, cast.NotRead{Part: "container", Name: "Matroska", Sure: true}},
		{"a sound", &casttest.Television{Unable: true, Types: mp4 + ",http-get:*:video/x-matroska:*"}, dts, cast.NotRead{Part: "audio", Name: "DTS"}},
		{"an image", &casttest.Television{Unable: true}, mediainfo.Format{Container: "MP4", Video: "HEVC", Audio: "AAC"}, cast.NotRead{Part: "video", Name: "HEVC"}},
		{"no idea", &casttest.Television{Unable: true}, usual, cast.NotRead{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			nextTo(t, c.tv)
			p, err := search(t)[0].Play(t.Context(), film(t, c.f))
			if err == nil {
				defer p.Close()
				_, err = until(t, p, func(cast.Status) bool { return false })
			}
			if !errors.Is(err, c.want) {
				t.Errorf("%v instead of %v", err, c.want)
			}
		})
	}
}

// TestNoPosition: a television that does not say where it is in the video plays it all the
// same, until it stops.
func TestNoPosition(t *testing.T) {
	tv := nextTo(t, &casttest.Television{Lost: true})
	p, err := search(t)[0].Play(t.Context(), film(t, usual))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if st, err := p.Status(t.Context()); err != nil || st.State == cast.Ended || st.Duration != 5400 {
			t.Fatalf("status %+v, %v", st, err)
		}
	}
	tv.Press("STOPPED")
	if _, err := until(t, p, is(cast.Ended)); err != nil {
		t.Error(err)
	}
}

// TestPlayLater: some televisions are not ready to play as soon as they have the video.
func TestPlayLater(t *testing.T) {
	tv := nextTo(t, &casttest.Television{Speed: 100, Refuse: map[string]int{"Play": 701}})
	d := search(t)[0]
	time.AfterFunc(500*time.Millisecond, func() { tv.Do(func() { tv.Refuse = nil }) })
	p, err := d.Play(t.Context(), film(t, usual))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err := until(t, p, is(cast.Playing)); err != nil {
		t.Error(err)
	}
}

// TestServer: the server of a playback gives the video and its subtitle to the device,
// and nothing else to nobody else.
func TestServer(t *testing.T) {
	tv := nextTo(t, &casttest.Television{})
	v := film(t, usual)
	v.Subtitle = &cast.Subtitle{Text: []byte("1\n00:00:01,000 --> 00:00:02,000\nHi\n"), Ext: ".srt"}
	p, err := search(t)[0].Play(t.Context(), v)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	video, _, _, _, _ := tv.Given()
	subtitle := strings.Replace(video, "video.mkv", "subtitle.srt", 1)
	key := strings.Split(video, "/")[3]
	if len(key) != 32 {
		t.Errorf("key %q", key)
	}
	ask := func(method, at string) (int, string) {
		r, _ := http.NewRequest(method, at, nil)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			return 0, ""
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, b := ask("GET", video); code != 200 || b != string(content) {
		t.Errorf("the video: %d, %d bytes", code, len(b))
	}
	if code, b := ask("GET", subtitle); code != 200 || !strings.Contains(b, "Hi") {
		t.Errorf("the subtitle: %d, %q", code, b)
	}
	for _, c := range []struct{ method, at string }{
		{"GET", strings.Replace(video, key, strings.Repeat("0", 32), 1)},
		{"GET", strings.Replace(video, key, "", 1)},
		{"GET", strings.Replace(video, key+"/video.mkv", "", 1)},
		{"GET", strings.Replace(video, key+"/", "", 1)},
		{"GET", strings.Replace(video, "video.mkv", "", 1)},
		{"GET", strings.Replace(video, "video.mkv", "Film.mkv", 1)},
		{"GET", strings.Replace(video, "video.mkv", "..%2f..%2fetc%2fpasswd", 1)},
		{"GET", strings.Replace(video, key+"/video.mkv", "api/status", 1)},
		{"POST", video}, {"PUT", video}, {"DELETE", video}, {"OPTIONS", video},
	} {
		if code, b := ask(c.method, c.at); code != 404 || strings.Contains(b, "film") {
			t.Errorf("%s %s: %d, %q", c.method, c.at, code, b)
		}
	}

	// another computer of the network, with the right address
	if runtime.GOOS == "darwin" {
		return // it has a single loopback address
	}
	other := &http.Client{Transport: &http.Transport{DialContext: (&net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 2)}}).DialContext}}
	if r, err := other.Get(video); err == nil {
		r.Body.Close()
		t.Errorf("another computer is answered: %s", r.Status)
	}
}

// TestDetailedLog: what the devices say is in the detailed log, without the address of the
// video.
func TestDetailedLog(t *testing.T) {
	transport, dir := http.DefaultTransport, t.TempDir()
	_, closeLog := diag.Setup(dir, true)
	defer func() {
		diag.SetDebug(false)
		http.DefaultTransport = transport
		_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
		closeLog()
	}()
	tv, chromecast := &casttest.Television{}, &casttest.Chromecast{}
	if err := errors.Join(tv.Start(), chromecast.Start()); err != nil {
		t.Fatal(err)
	}
	old := cast.System
	defer func() { cast.System = old; tv.Off(); chromecast.Off() }()
	var b []byte
	for says, on := range map[string]cast.Network{`"Salon & co": playing`: tv.Network(), "MEDIA_STATUS": chromecast.Network()} {
		cast.System = on
		p, err := search(t)[0].Play(t.Context(), film(t, usual))
		if err != nil {
			t.Fatal(err)
		}
		_, err = until(t, p, func(cast.Status) bool {
			b, _ = os.ReadFile(filepath.Join(dir, diag.LogFile))
			return bytes.Contains(b, []byte(says))
		})
		if err != nil {
			t.Error(err)
		}
		p.Close()
	}
	at, _, _, _, _ := tv.Given()
	load, _, _ := chromecast.Given()
	for _, video := range []string{at, load["media"].(map[string]any)["contentId"].(string)} {
		if key := strings.Split(video, "/")[3]; len(key) != 32 || bytes.Contains(b, []byte(key)) {
			t.Errorf("the key %q is in the log", key)
		}
	}
}

// TestClient: a device cannot lead Cinearr elsewhere, nor give it an endless answer.
func TestClient(t *testing.T) {
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.URL.Path == "/away" {
			http.Redirect(w, r, "/long", http.StatusFound)
			return
		}
		for range 3 * cast.MaxAnswer / 1000 {
			_, _ = w.Write(make([]byte, 1000))
		}
	}))
	defer srv.Close()
	near := cast.NewClient(func(a netip.Addr) bool { return a.IsLoopback() })
	r, err := near.Get(srv.URL + "/long")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if len(b) != cast.MaxAnswer {
		t.Errorf("%d bytes read", len(b))
	}
	if r, err = near.Get(srv.URL + "/away"); err != nil || r.StatusCode != http.StatusFound {
		t.Errorf("a redirection: %v, %v", r, err)
	} else {
		r.Body.Close()
	}
	asked = 0
	usually := cast.NewClient(cast.System.Near)
	for _, at := range []string{srv.URL, strings.Replace(srv.URL, "127.0.0.1", "localhost", 1), "http://192.0.2.1/", "http://[::1]:1/", "http://8.8.8.8/"} {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, at, nil)
		if r, err := usually.Do(req); err == nil {
			r.Body.Close()
			t.Errorf("%s is reached", at)
		} else if errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: something was sent", at)
		}
		cancel()
	}
	if asked != 0 {
		t.Errorf("%d requests", asked)
	}
}
