package app

import (
	"testing"
	"time"

	"cinearr/internal/bt/portmap"
	"cinearr/internal/bt/portmap/portmaptest"
	"cinearr/internal/dlclient"
)

// The port of the integrated client is opened on the router by default, and
// shown on the Downloads page; the choice of another client withdraws it,
// and an installation that never used the integrated client asks nothing.
func TestRouterPort(t *testing.T) {
	r := &portmaptest.Router{UPnP: true}
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	portmap.System = r.Network()
	t.Cleanup(func() { portmap.System = portmap.Network{}; r.Close() })
	a := testApp(t)
	t.Cleanup(a.Close)
	use := func(c dlclient.Settings) {
		t.Helper()
		s := a.Store.Settings()
		s.Client = c
		if err := a.Store.SaveSettings(s); err != nil {
			t.Fatal(err)
		}
		a.Downloader()
	}
	until := func(what string, cond func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); !cond(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("timeout: ", what)
			}
		}
	}
	external := dlclient.Settings{Kind: dlclient.QBittorrent, URL: "http://127.0.0.1:1"}
	use(external)
	time.Sleep(200 * time.Millisecond)
	if _, n, _ := r.Count(); n != 0 {
		t.Errorf("%d packets with another client", n)
	}
	builtin := dlclient.Settings{Kind: dlclient.Builtin, SavePath: t.TempDir(), Port: freePort(), RatioLimit: -1}
	use(builtin)
	until("open", func() bool { d := a.Downloads(); return d.OpenPort == builtin.Port && d.Port == builtin.Port })
	use(external)
	until("withdrawn", func() bool { n, _, _ := r.Count(); return n == 0 && a.Downloads().OpenPort == 0 })
	use(builtin)
	until("open again", func() bool { return a.Downloads().OpenPort == builtin.Port })
	builtin.NoPortMap = true
	use(builtin)
	until("unticked", func() bool { n, _, _ := r.Count(); return n == 0 && a.Downloads().OpenPort == 0 })
}
