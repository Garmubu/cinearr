package cast

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"cinearr/internal/diag"
)

// server gives a device the video that it plays and its subtitle, nothing else: their
// addresses hold a key that cannot be guessed, and no other computer is answered. The
// interface and the API of Cinearr are not there.
type server struct {
	http     *http.Server
	path     string // of the video
	subtitle []byte
	media    media

	asked atomic.Bool // the device came for the video
}

const videoName, subtitleName = "video", "subtitle"

var subtitleTypes = map[string]string{".srt": "text/srt; charset=utf-8", ".vtt": "text/vtt; charset=utf-8"}

// serve opens the server of a playback, on the network of the device only.
func serve(device netip.Addr, v Video, how served, subtitle []byte) (*server, media, error) {
	fi, err := os.Stat(v.Path)
	if err != nil {
		return nil, media{}, err
	}
	// the address of this computer that the device sees; nothing is sent
	c, err := net.Dial("udp", netip.AddrPortFrom(device, 9).String())
	if err != nil {
		return nil, media{}, err
	}
	local := c.LocalAddr().(*net.UDPAddr).AddrPort().Addr()
	_ = c.Close()
	ln, err := net.Listen("tcp", netip.AddrPortFrom(local, 0).String())
	if err != nil {
		return nil, media{}, err
	}
	secret := make([]byte, 16)
	_, _ = rand.Read(secret)
	m := media{served: how, key: hex.EncodeToString(secret), title: v.Title, size: fi.Size(), duration: v.Format.Duration}
	base := "http://" + ln.Addr().String() + "/" + m.key + "/"
	m.video = base + videoName + containers[v.Format.Container].ext // some devices go by the extension
	if subtitle != nil {
		m.subtitle, m.language = base+subtitleName+how.subtitles, v.Subtitle.Language
	}
	s := &server{path: v.Path, subtitle: subtitle, media: m}
	s.http = &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10,
		ErrorLog: log.New(io.Discard, "", 0)} // what a device sends is no news
	go func() { _ = s.http.Serve(only{ln, device}) }()
	return s, m, nil
}

// close cuts the connections of the device too.
func (s *server) close() { _ = s.http.Close() }

// only hangs up on every other computer than the device, before a word.
type only struct {
	net.Listener
	device netip.Addr
}

func (l only) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if from, ok := c.RemoteAddr().(*net.TCPAddr); ok && from.AddrPort().Addr().Unmap() == l.device {
			return c, nil
		}
		_ = c.Close()
	}
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if subtle.ConstantTimeCompare([]byte(key), []byte(s.media.key)) != 1 ||
		r.Method != http.MethodGet && r.Method != http.MethodHead && (r.Method != http.MethodOptions || !s.media.page) {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	if s.media.page { // that of the player of a Chromecast, which is a site of Google
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Headers", "Range, Content-Type, Accept-Encoding")
		h.Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges")
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	switch name, _, _ = strings.Cut(name, "."); {
	case name == videoName:
		if !s.asked.Swap(true) {
			diag.Printf("[television] the video is being read by %q", r.UserAgent())
		}
		diag.Debugf("[television] %s of the video, range %q", r.Method, r.Header.Get("Range"))
		f, err := os.Open(s.path)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			http.NotFound(w, r)
			return
		}
		h.Set("Content-Type", s.media.mime)
		if s.media.features != "" {
			h.Set("transferMode.dlna.org", "Streaming")
			h.Set("contentFeatures.dlna.org", s.media.features)
			if s.media.subtitle != "" { // where Samsung looks for it
				h.Set("CaptionInfo.sec", s.media.subtitle)
			}
		}
		http.ServeContent(w, r, "", fi.ModTime(), f)
	case name == subtitleName && s.subtitle != nil:
		h.Set("Content-Type", subtitleTypes[s.media.subtitles])
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(s.subtitle))
	default:
		http.NotFound(w, r)
	}
}
