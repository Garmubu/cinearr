package cast

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/mdns"

	"cinearr/internal/diag"
	"cinearr/internal/mediainfo"
)

// The Chromecasts, and the televisions that do the same: found by their announce on the
// network (mDNS), and driven by the protocol of castv2.go.

const castService = "_googlecast._tcp"

// queryMDNS asks a network of this computer who offers the service of the Chromecasts.
func queryMDNS(ctx context.Context, on *net.Interface) ([]*mdns.ServiceEntry, error) {
	entries := make(chan *mdns.ServiceEntry, 64) // read afterwards: they change until the end
	err := mdns.QueryContext(ctx, &mdns.QueryParam{Service: castService, Domain: "local", Timeout: searchTime, Interface: on,
		Entries: entries, DisableIPv6: true, Logger: log.New(io.Discard, "", 0)})
	close(entries)
	var out []*mdns.ServiceEntry
	for e := range entries {
		out = append(out, e)
	}
	return out, err
}

// searchChromecasts asks each network of this computer: one that fails does not hold the
// others.
func searchChromecasts(ctx context.Context, on []net.Interface, found func(Device)) error {
	var mu sync.Mutex
	seen := map[string]bool{}
	errs := make([]error, len(on))
	var wg sync.WaitGroup
	for i := range on {
		wg.Go(func() {
			entries, err := System.MDNS(ctx, &on[i])
			errs[i] = err
			for _, e := range entries {
				d, ok := chromecastOf(e)
				mu.Lock()
				if ok && !seen[d.ID] {
					seen[d.ID] = true
					found(d)
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if len(on) > 0 && !slices.Contains(errs, nil) {
		return errors.Join(errs...)
	}
	return nil
}

// chromecastOf reads the announce of a device; other things answer any question too.
func chromecastOf(e *mdns.ServiceEntry) (Device, bool) {
	name, ok := strings.CutSuffix(e.Name, "."+castService+".local.")
	addr, isAddr := netip.AddrFromSlice(e.AddrV4)
	if addr = addr.Unmap(); !ok || !isAddr || !System.Near(addr) || e.Port <= 0 || e.Port > 65535 {
		return Device{}, false
	}
	about := map[string]string{}
	for _, f := range e.InfoFields {
		k, v, _ := strings.Cut(plainText(f), "=")
		about[k] = v
	}
	// what it can do: the first bit is an image, which a speaker does not have
	if can, err := strconv.Atoi(about["ca"]); err == nil && can&1 == 0 {
		return Device{}, false
	}
	d := Device{ID: "cast:" + about["id"], Name: about["fn"], Model: about["md"], Kind: "Chromecast", addr: addr,
		remote: &chromecast{at: netip.AddrPortFrom(addr, uint16(e.Port))}}
	if about["id"] == "" {
		d.ID += plainText(name)
	}
	if d.Name == "" {
		d.Name = plainText(name)
	}
	diag.Debugf("[television] %s: %q, %s, Chromecast", addr, d.Name, d.Model)
	return d, true
}

// plainText reads a text as the module that reads the announces writes it: the signs that
// are not those of English are there by their number, "T\195\169l\195\169".
func plainText(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		if i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 10, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		i++
		b.WriteByte(s[i])
	}
	return strings.ToValidUTF8(b.String(), "?")
}

// player is the program of the device that plays a video by its address (the Default
// Media Receiver).
const player = "CC1AD845"

// chromecast is the remote control of a device.
type chromecast struct {
	at netip.AddrPort

	mu      sync.Mutex
	link    *link
	session string // the program that plays the video, by the name of its launch
	program string // and by the one that it answers to
	media   int    // number of the video there, 0 before it has one
	over    bool   // the program was closed
	volumes castVolume
}

type castVolume struct {
	Level   *float64 `json:"level"`
	Control string   `json:"controlType"`
}

// programs is the status of a device.
type programs struct {
	Applications []castProgram `json:"applications"`
	Volume       castVolume    `json:"volume"`
}

type castProgram struct {
	AppID       string `json:"appId"`
	SessionID   string `json:"sessionId"`
	TransportID string `json:"transportId"`
}

// castMedia is the status of a video.
type castMedia struct {
	ID     int     `json:"mediaSessionId"`
	State  string  `json:"playerState"`
	Reason string  `json:"idleReason"`
	Time   float64 `json:"currentTime"`
	Media  struct {
		Duration float64 `json:"duration"`
	} `json:"media"`
}

// castReads are what every Chromecast plays; none reads the others below.
var (
	castContainers = map[string]string{"MP4": "video/mp4", "Matroska": "video/x-matroska", "Ogg": "video/ogg"}
	castNever      = []string{"DTS", "TrueHD", "MPEG-1", "MPEG-2", "MPEG-4", "VC-1", "MP2"}
)

func (c *chromecast) prepare(_ context.Context, f mediainfo.Format) (served, error) {
	mime, ok := castContainers[f.Container]
	switch {
	case !ok:
		return served{}, NotRead{Part: "container", Name: f.Container, Sure: true}
	case slices.Contains(castNever, f.Video):
		return served{}, NotRead{Part: "video", Name: f.Video, Sure: true}
	case slices.Contains(castNever, f.Audio):
		return served{}, NotRead{Part: "audio", Name: f.Audio, Sure: true}
	}
	return served{mime: mime, subtitles: ".vtt", page: true}, nil
}

// connected gives the connection to the device, opened again when it was lost.
func (c *chromecast) connected(ctx context.Context) (*link, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.link != nil {
		select {
		case <-c.link.over:
			c.link = nil
		default:
			return c.link, nil
		}
	}
	l, err := dial(ctx, c.at, c.hear)
	if err != nil {
		return nil, err
	}
	if c.program != "" { // the video goes on without us
		if err := l.join(c.program); err != nil {
			l.close()
			return nil, err
		}
	}
	c.link = l
	return l, nil
}

// hear keeps what the device says by itself.
func (c *chromecast) hear(a answer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch a.Type {
	case "RECEIVER_STATUS":
		var st programs
		if json.Unmarshal(a.Status, &st) != nil {
			return
		}
		if st.Volume.Level != nil {
			c.volumes = st.Volume
		}
		// another program may take the place of this one
		if c.session != "" && !slices.ContainsFunc(st.Applications, func(p castProgram) bool { return p.SessionID == c.session }) {
			c.over = true
		}
	case "CLOSE":
		if a.from == c.program && c.program != "" {
			c.over = true
		}
	}
}

func (c *chromecast) load(ctx context.Context, m media) error {
	ctx, cancel := context.WithTimeout(ctx, startTime)
	defer cancel()
	c.mu.Lock()
	c.session, c.program, c.media, c.over = "", "", 0, false
	c.mu.Unlock()
	l, err := c.connected(ctx)
	if err != nil {
		return err
	}
	session, program, err := launch(ctx, l)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.session, c.program = session, program
	c.mu.Unlock()
	if err := l.join(program); err != nil {
		return err
	}
	video := map[string]any{"contentId": m.video, "contentType": m.mime, "streamType": "BUFFERED", "metadata": map[string]any{"metadataType": 0, "title": m.title}}
	if m.duration > 0 {
		video["duration"] = m.duration
	}
	what := map[string]any{"type": "LOAD", "sessionId": session, "autoplay": true, "currentTime": 0, "media": video}
	if m.subtitle != "" {
		video["tracks"] = []any{map[string]any{"trackId": 1, "type": "TEXT", "subtype": "SUBTITLES", "trackContentId": m.subtitle,
			"trackContentType": "text/vtt", "name": m.language, "language": m.language}}
		video["textTrackStyle"] = map[string]any{"foregroundColor": "#FFFFFFFF", "backgroundColor": "#00000000", "edgeType": "OUTLINE", "edgeColor": "#000000FF"}
		what["activeTrackIds"] = []int{1}
	}
	a, err := l.ask(ctx, program, aboutMedia, what)
	if err != nil {
		return err
	}
	st, ok := a.video()
	if !ok {
		return refusal{error: fmt.Errorf("LOAD: %s %s %d", a.Type, a.Reason, a.Detail), unfound: true}
	}
	c.mu.Lock()
	c.media = st.ID
	c.mu.Unlock()
	return nil
}

// launch starts the program that plays the videos, or finds the one that runs.
func launch(ctx context.Context, l *link) (session, program string, err error) {
	what := map[string]any{"type": "LAUNCH", "appId": player}
	for {
		a, err := l.ask(ctx, platform, aboutReceiver, what)
		if err != nil {
			return "", "", err
		}
		if a.Type == "LAUNCH_ERROR" || a.Type == "INVALID_REQUEST" {
			return "", "", refusal{error: fmt.Errorf("LAUNCH: %s %s", a.Type, a.Reason)}
		}
		var st programs
		if json.Unmarshal(a.Status, &st) == nil {
			for _, p := range st.Applications {
				if p.AppID == player && p.TransportID != "" {
					return p.SessionID, p.TransportID, nil
				}
			}
		}
		what = map[string]any{"type": "GET_STATUS"} // it is starting
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-time.After(System.Second / 2):
		}
	}
}

// video reads the status of the video in an answer.
func (a answer) video() (castMedia, bool) {
	var list []castMedia
	if a.Type != "MEDIA_STATUS" || json.Unmarshal(a.Status, &list) != nil || len(list) == 0 {
		return castMedia{}, false
	}
	return list[0], true
}

// order sends a request about the video.
func (c *chromecast) order(ctx context.Context, what map[string]any) (answer, error) {
	ctx, cancel := context.WithTimeout(ctx, actionTime)
	defer cancel()
	l, err := c.connected(ctx)
	if err != nil {
		return answer{}, err
	}
	c.mu.Lock()
	program, number := c.program, c.media
	c.mu.Unlock()
	if what["type"] != "GET_STATUS" {
		what["mediaSessionId"] = number
	}
	a, err := l.ask(ctx, program, aboutMedia, what)
	if err == nil && a.Type != "MEDIA_STATUS" {
		err = refusal{error: fmt.Errorf("%v: %s %s", what["type"], a.Type, a.Reason)}
	}
	return a, err
}

func (c *chromecast) pause(ctx context.Context) error {
	_, err := c.order(ctx, map[string]any{"type": "PAUSE"})
	return err
}

func (c *chromecast) resume(ctx context.Context) error {
	_, err := c.order(ctx, map[string]any{"type": "PLAY"})
	return err
}

func (c *chromecast) seek(ctx context.Context, seconds float64) error {
	_, err := c.order(ctx, map[string]any{"type": "SEEK", "currentTime": seconds})
	return err
}

// ofDevice sends a request about the device itself.
func (c *chromecast) ofDevice(ctx context.Context, what map[string]any) error {
	ctx, cancel := context.WithTimeout(ctx, actionTime)
	defer cancel()
	l, err := c.connected(ctx)
	if err != nil {
		return err
	}
	a, err := l.ask(ctx, platform, aboutReceiver, what)
	if err == nil && a.Type != "RECEIVER_STATUS" {
		err = refusal{error: fmt.Errorf("%v: %s %s", what["type"], a.Type, a.Reason)}
	}
	return err
}

func (c *chromecast) volume(ctx context.Context, percent int) error {
	return c.ofDevice(ctx, map[string]any{"type": "SET_VOLUME", "volume": map[string]any{"level": float64(percent) / 100}})
}

// stop closes the program: the television goes back to what it showed.
func (c *chromecast) stop(ctx context.Context) error {
	c.mu.Lock()
	session := c.session
	c.mu.Unlock()
	return c.ofDevice(ctx, map[string]any{"type": "STOP", "sessionId": session})
}

func (c *chromecast) status(ctx context.Context) (report, error) {
	a, err := c.order(ctx, map[string]any{"type": "GET_STATUS"})
	c.mu.Lock()
	defer c.mu.Unlock()
	out := report{Status: Status{State: Ended, Volume: -1}}
	if c.over {
		return out, nil
	}
	if err != nil {
		return report{}, err
	}
	if c.volumes.Level != nil && c.volumes.Control != "fixed" {
		out.Volume = min(max(int(*c.volumes.Level*100+.5), 0), 100)
	}
	st, ok := a.video()
	if !ok { // none any more
		return out, nil
	}
	if st.ID != c.media {
		out.another = true
		return out, nil
	}
	out.Position, out.Duration = max(st.Time, 0), max(st.Media.Duration, 0)
	switch st.State {
	case "PLAYING":
		out.State = Playing
	case "PAUSED":
		out.State = Paused
	case "IDLE":
		out.failed = st.Reason == "ERROR"
	default: // BUFFERING, LOADING
		out.State = Loading
	}
	return out, nil
}

// castRare are the codecs that depend on the model, or on the television behind it.
var castRare = []struct{ part, name string }{{"video", "HEVC"}, {"video", "AV1"}, {"video", "VP9"}, {"audio", "E-AC-3"}, {"audio", "AC-3"}}

func (c *chromecast) unread(f mediainfo.Format) NotRead {
	for _, r := range castRare {
		if r.part == "video" && r.name == f.Video || r.part == "audio" && r.name == f.Audio {
			return NotRead{Part: r.part, Name: r.name}
		}
	}
	return NotRead{}
}

func (c *chromecast) close() {
	c.mu.Lock()
	l := c.link
	c.link = nil
	c.mu.Unlock()
	if l != nil {
		l.close()
	}
}
