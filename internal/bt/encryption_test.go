package bt

import (
	"bytes"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"cinearr/internal/bt/mse"
	"cinearr/internal/proxy"
)

// The nine pairs of settings: a magnet link downloaded whole (metadata, then
// every piece checked) through a SOCKS5 proxy that sees the bytes, or no
// connection when one asks for the encryption and the other refuses it.
func TestEncryption(t *testing.T) {
	names := map[mse.Policy]string{mse.Preferred: "preferred", mse.Required: "required", mse.Disabled: "disabled"}
	for _, ours := range []mse.Policy{mse.Preferred, mse.Required, mse.Disabled} {
		for _, theirs := range []mse.Policy{mse.Preferred, mse.Required, mse.Disabled} {
			t.Run(names[ours]+" to "+names[theirs], func(t *testing.T) {
				tr := newTracker(t)
				a := newSession(t, Config{Encryption: theirs})
				src, hash := shared(t, a, []string{tr.url()}, AddOptions{}, nil)
				host := fmt.Sprintf("seeder.example:%d", a.Port())
				tr.mu.Lock()
				tr.names[a.Port()] = "seeder.example"
				tr.mu.Unlock()
				site, _ := url.Parse(tr.srv.URL)
				px := newSOCKS5(t, map[string]string{host: fmt.Sprintf("127.0.0.1:%d", a.Port()), "tracker.example:80": site.Host})
				b := newSession(t, Config{Encryption: ours, Proxy: proxy.Settings{Type: "socks5", Host: "127.0.0.1", Port: px.ln.Addr().(*net.TCPAddr).Port}})
				dest := t.TempDir()
				if _, err := b.AddMagnet("magnet:?xt=urn:btih:"+hash+"&tr="+url.QueryEscape("http://tracker.example/announce"), AddOptions{SavePath: dest}); err != nil {
					t.Fatal(err)
				}
				if ours != theirs && ours != mse.Preferred && theirs != mse.Preferred {
					waitFor(t, "call", func() bool { px.mu.Lock(); defer px.mu.Unlock(); return slices.Contains(px.seen, host) })
					time.Sleep(time.Second)
					if st, _ := b.Get(hash); st.Size != 0 || st.Peers != 0 {
						t.Errorf("connected: %+v", st)
					}
					return
				}
				waitFor(t, "download", func() bool { st, _ := b.Get(hash); return st.Done })
				sameFiles(t, src, filepath.Join(dest, "Film (2001)"))
				px.mu.Lock()
				defer px.mu.Unlock()
				clear := bytes.Contains(px.wire.Bytes(), []byte(protocol))
				if want := ours == mse.Disabled || theirs == mse.Disabled; clear != want {
					t.Errorf("in clear: %v, want %v", clear, want)
				}
			})
		}
	}
}
