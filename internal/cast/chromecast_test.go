package cast_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/mdns"

	"cinearr/internal/cast"
	"cinearr/internal/cast/casttest"
	"cinearr/internal/mediainfo"
)

// nextToChromecast is the network of the tests, next to a Chromecast.
func nextToChromecast(t *testing.T, c *casttest.Chromecast) *casttest.Chromecast {
	t.Helper()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	old := cast.System
	cast.System = c.Network()
	t.Cleanup(func() { cast.System = old; c.Off() })
	return c
}

// TestSearchChromecast: the Chromecasts of the local network that have an image, beside
// the DLNA televisions.
func TestSearchChromecast(t *testing.T) {
	c := nextToChromecast(t, &casttest.Chromecast{})
	if list := search(t); len(list) != 1 || list[0].ID != "cast:abc" || list[0].Name != "Télé \\ salon" || list[0].Model != "Chromecast Ultra" || list[0].Kind != "Chromecast" {
		t.Errorf("devices: %+v", list)
	}
	tv := &casttest.Television{}
	if err := tv.Start(); err != nil {
		t.Fatal(err)
	}
	defer tv.Off()
	cast.System = casttest.Together(tv, c)
	var kinds []string
	for try := 0; len(kinds) < 2 && try < 5; try++ {
		kinds = nil
		for _, d := range search(t) {
			kinds = append(kinds, d.Kind)
		}
	}
	slices.Sort(kinds)
	if !slices.Equal(kinds, []string{"Chromecast", "DLNA"}) {
		t.Errorf("both: %v", kinds)
	}
	// a search that fails does not hold the other one
	cast.System.SSDP = "nowhere"
	if list := search(t); list[0].Kind != "Chromecast" {
		t.Errorf("without the search of the televisions: %+v", list)
	}
	cast.System = casttest.Together(tv, c)
	cast.System.MDNS = func(context.Context, *net.Interface) ([]*mdns.ServiceEntry, error) { return nil, io.EOF }
	if list := search(t); list[0].Kind != "DLNA" {
		t.Errorf("without the search of the Chromecasts: %+v", list)
	}
}

// TestChromecast: the device is given the video and its subtitle, and the remote control
// works.
func TestChromecast(t *testing.T) {
	c := nextToChromecast(t, &casttest.Chromecast{Speed: 60, Late: true})
	v := film(t, usual)
	v.Subtitle = &cast.Subtitle{Text: []byte("1\n00:00:01,000 --> 00:00:02,000\nTom & Élan\n"), Ext: ".srt", Delay: time.Second, Language: "fr"}
	p, err := search(t)[0].Play(t.Context(), v)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	st, err := until(t, p, func(s cast.Status) bool { return is(cast.Playing)(s) && s.Volume >= 0 })
	if err != nil || st.Duration != 5400 || st.Volume != 10 {
		t.Fatalf("status %+v, %v", st, err)
	}
	load, read, subtitle := c.Given()
	media := load["media"].(map[string]any)
	if !bytes.Equal(read, content) || media["contentType"] != "video/x-matroska" || media["metadata"].(map[string]any)["title"] != v.Title || load["autoplay"] != true {
		t.Errorf("%d bytes read, %v", len(read), load)
	}
	if subtitle != "WEBVTT\n\n00:00:02.000 --> 00:00:03.000\nTom &amp; Élan\n\n" || len(load["activeTrackIds"].([]any)) != 1 {
		t.Errorf("subtitle: %q, %v", subtitle, load["activeTrackIds"])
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
	must(p.Seek(t.Context(), 3661.5))
	if st, _ := until(t, p, is(cast.Paused)); st.Position != 3661.5 {
		t.Errorf("position %v", st.Position)
	}
	must(p.Volume(t.Context(), 70))
	if _, _, v := c.Shows(); v != .7 {
		t.Errorf("volume %v", v)
	}
	must(p.Resume(t.Context()))
	if _, err := until(t, p, func(s cast.Status) bool { return s.State == cast.Playing && s.Position > 3662 && s.Volume == 70 }); err != nil {
		t.Fatal(err)
	}

	// the connection is lost, not the video
	c.Drop()
	if _, err := until(t, p, func(s cast.Status) bool { _, n, _ := c.Counts(); return s.State == cast.Playing && n == 1 }); err != nil {
		t.Fatalf("after a cut: %v", err)
	}
	must(p.Pause(t.Context()))
	if _, err := until(t, p, is(cast.Paused)); err != nil {
		t.Fatal(err)
	}
	if _, _, pongs := c.Counts(); pongs != 2 {
		t.Errorf("%d answers to its calls", pongs)
	}

	must(p.Stop(t.Context()))
	if st, err := until(t, p, is(cast.Ended)); err != nil || st.Position < 3661 {
		t.Errorf("stopped: %+v, %v", st, err)
	}
	if got, want := c.Actions(), []string{"LAUNCH", "LOAD", "PAUSE", "SEEK", "SET_VOLUME", "PLAY", "PAUSE", "STOP"}; !slices.Equal(got, want) {
		t.Errorf("actions: %q", got)
	}
	p.Close()
	if r, err := http.Get(media["contentId"].(string)); err == nil {
		r.Body.Close()
		t.Error("the server still answers after the end")
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, n, _ := c.Counts(); n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the connection to the device stays open")
		}
	}
}

// TestChromecastEnd: a video ends by itself, when another one or another program takes its
// place, or when the device restarts or is unplugged.
func TestChromecastEnd(t *testing.T) {
	for name, c := range map[string]struct {
		end  func(*casttest.Chromecast)
		want error
	}{
		"to its end":      {func(c *casttest.Chromecast) { c.Do(func() { c.Speed = 1e6 }) }, nil},
		"another video":   {func(c *casttest.Chromecast) { c.Take("") }, nil},
		"another program": {func(c *casttest.Chromecast) { c.Take("other") }, nil},
		"restarted":       {(*casttest.Chromecast).Restart, nil},
		"unplugged":       {(*casttest.Chromecast).Off, cast.ErrLost},
	} {
		t.Run(name, func(t *testing.T) {
			device := nextToChromecast(t, &casttest.Chromecast{Speed: 100})
			p, err := search(t)[0].Play(t.Context(), film(t, usual))
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			if _, err := until(t, p, is(cast.Playing)); err != nil {
				t.Fatal(err)
			}
			c.end(device)
			if _, err := until(t, p, is(cast.Ended)); !errors.Is(err, c.want) {
				t.Errorf("%v instead of %v", err, c.want)
			}
		})
	}
}

// TestChromecastNotPlayed: the reason of a video that is not sent, or does not start.
func TestChromecastNotPlayed(t *testing.T) {
	with := func(container, video, audio string) mediainfo.Format {
		return mediainfo.Format{Container: container, Video: video, Audio: audio}
	}
	for _, c := range []struct {
		name string
		to   *casttest.Chromecast
		f    mediainfo.Format
		want error
		sent bool
	}{
		{"a container", &casttest.Chromecast{}, with("AVI", "", ""), cast.NotRead{Part: "container", Name: "AVI", Sure: true}, false},
		{"a sound", &casttest.Chromecast{}, with("Matroska", "H.264", "DTS"), cast.NotRead{Part: "audio", Name: "DTS", Sure: true}, false},
		{"an image", &casttest.Chromecast{}, with("Matroska", "MPEG-4", "MP3"), cast.NotRead{Part: "video", Name: "MPEG-4", Sure: true}, false},
		{"an image of the recent ones", &casttest.Chromecast{Unable: true}, with("Matroska", "HEVC", "AAC"), cast.NotRead{Part: "video", Name: "HEVC"}, true},
		{"no idea", &casttest.Chromecast{Unable: true}, usual, cast.NotRead{}, true},
		{"a wall between them", &casttest.Chromecast{Deaf: true}, usual, cast.ErrNotAsked, true},
		{"no right to", &casttest.Chromecast{Busy: true}, usual, cast.ErrRefused, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			nextToChromecast(t, c.to)
			p, err := search(t)[0].Play(t.Context(), film(t, c.f))
			if err == nil {
				p.Close()
			}
			if !errors.Is(err, c.want) || slices.Contains(c.to.Actions(), "LOAD") != c.sent {
				t.Errorf("%v instead of %v, %v", err, c.want, c.to.Actions())
			}
		})
	}
}

// TestChromecastServer: the page of the player is allowed to read the subtitle, and
// nothing else changes in the server.
func TestChromecastServer(t *testing.T) {
	c := nextToChromecast(t, &casttest.Chromecast{Fixed: true})
	p, err := search(t)[0].Play(t.Context(), film(t, usual))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if st, err := until(t, p, is(cast.Playing)); err != nil || st.Volume != -1 {
		t.Errorf("a volume that cannot be changed: %+v, %v", st, err)
	}
	load, _, _ := c.Given()
	at := load["media"].(map[string]any)["contentId"].(string)
	for _, ask := range []struct {
		method, at string
		code       int
	}{
		{"GET", at, 200}, {"HEAD", at, 200}, {"OPTIONS", at, 204}, {"POST", at, 404},
		{"OPTIONS", strings.Replace(at, "/video", "0/video", 1), 404}, {"GET", strings.Replace(at, "video.mkv", "subtitle.vtt", 1), 404},
	} {
		r, _ := http.NewRequest(ask.method, ask.at, nil)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != ask.code || (resp.Header.Get("Access-Control-Allow-Origin") == "*") != (ask.code < 300 || ask.at == strings.Replace(at, "video.mkv", "subtitle.vtt", 1)) {
			t.Errorf("%s %s: %d %v", ask.method, ask.at, resp.StatusCode, resp.Header)
		}
	}
}

// TestQueryMDNS: the question itself, on the loopback interface, to a device that answers
// as the standard says.
func TestQueryMDNS(t *testing.T) {
	list, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list, func(i net.Interface) bool { return i.Flags&net.FlagLoopback != 0 })
	if i < 0 {
		t.Skip("no loopback interface")
	}
	quiet := log.New(io.Discard, "", 0)
	zone, err := mdns.NewMDNSService("Chromecast-é 1", "_googlecast._tcp", "", "device.local.", 8009, []net.IP{net.IPv4(127, 0, 0, 1)}, []string{"id=abc", "fn=Télé", "md=Chromecast", "ca=4101"})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := mdns.NewServer(&mdns.Config{Zone: zone, Iface: &list[i], Logger: quiet})
	if err != nil {
		t.Skip(err)
	}
	defer srv.Shutdown()
	entries, err := cast.QueryMDNS(t.Context(), &list[i])
	if err != nil || len(entries) == 0 {
		t.Skipf("the system does not carry the questions there: %v", err)
	}
	old := cast.System
	cast.System.Near = func(a netip.Addr) bool { return a.IsLoopback() }
	defer func() { cast.System = old }()
	d, ok := cast.ChromecastOf(entries[0])
	if !ok || d.ID != "cast:abc" || d.Name != "Télé" || d.Model != "Chromecast" {
		t.Errorf("%+v: %+v, %v", entries[0], d, ok)
	}
}
