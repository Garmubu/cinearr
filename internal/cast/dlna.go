package cast

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/huin/goupnp"
	"github.com/huin/goupnp/httpu"
	"github.com/huin/goupnp/soap"
	"github.com/huin/goupnp/ssdp"

	"cinearr/internal/diag"
	"cinearr/internal/mediainfo"
)

// The televisions and players that follow DLNA (UPnP AV): goupnp finds them and carries
// the requests.

const (
	rendererType   = "urn:schemas-upnp-org:device:MediaRenderer:1"
	transportType  = "urn:schemas-upnp-org:service:AVTransport:"
	renderingType  = "urn:schemas-upnp-org:service:RenderingControl:"
	connectionType = "urn:schemas-upnp-org:service:ConnectionManager:"
)

// searchTime is how long the devices have to answer.
const searchTime = 3 * time.Second

// asker sends the requests of a search to the address of System.
type asker struct{ *httpu.HTTPUClient }

func (a asker) DoWithContext(r *http.Request, times int) ([]*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = System.SSDP
	return a.HTTPUClient.DoWithContext(r, times)
}

// searchDLNA asks each network of this computer: one that fails does not hold the others.
func searchDLNA(ctx context.Context, from []netip.Addr, found func(Device)) error {
	var mu sync.Mutex
	seen := map[string]bool{}
	first := func(key string) bool {
		mu.Lock()
		defer mu.Unlock()
		defer func() { seen[key] = true }()
		return !seen[key]
	}
	errs := make([]error, len(from))
	var wg sync.WaitGroup
	for i, a := range from {
		wg.Go(func() {
			c, err := httpu.NewHTTPUClientAddr(a.String())
			if err != nil {
				errs[i] = err
				return
			}
			defer c.Close()
			ctx, cancel := context.WithTimeout(ctx, searchTime)
			defer cancel()
			answers, err := ssdp.RawSearch(ctx, asker{c}, rendererType, 3)
			errs[i] = err
			for _, answer := range answers {
				if at, err := answer.Location(); err == nil && first(at.String()) {
					wg.Go(func() {
						if d, ok := describe(ctx, at); ok && first(d.ID) {
							found(d)
						}
					})
				}
			}
		})
	}
	wg.Wait()
	if len(seen) == 0 && !slices.Contains(errs, nil) {
		return errors.Join(errs...)
	}
	return nil
}

// describe reads the description of the device at an address of the local network.
func describe(ctx context.Context, at *url.URL) (Device, bool) {
	addr, err := netip.ParseAddr(at.Hostname())
	if err != nil || !System.Near(addr.Unmap()) || at.Scheme != "http" {
		return Device{}, false
	}
	addr = addr.Unmap()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	root, err := goupnp.DeviceByURLCtx(ctx, at)
	if err != nil {
		diag.Debugf("[television] %s: %v", addr, err)
		return Device{}, false
	}
	// the services of the device are nowhere else than on it
	client := newClient(func(a netip.Addr) bool { return a == addr })
	r := &renderer{}
	root.Device.VisitServices(func(s *goupnp.Service) {
		if !s.ControlURL.Ok {
			return
		}
		at := &service{Service: s, soap: soap.SOAPClient{EndpointURL: s.ControlURL.URL, HTTPClient: *client}}
		switch {
		case r.transport == nil && strings.HasPrefix(s.ServiceType, transportType):
			r.transport = at
		case r.rendering == nil && strings.HasPrefix(s.ServiceType, renderingType):
			r.rendering = at
		case r.connection == nil && strings.HasPrefix(s.ServiceType, connectionType):
			r.connection = at
		}
	})
	d := root.Device
	diag.Debugf("[television] %s: %q, %s %s, plays videos: %v", addr, d.FriendlyName, d.Manufacturer, d.ModelName, r.transport != nil)
	if r.transport == nil {
		return Device{}, false
	}
	out := Device{ID: d.UDN, Name: strings.TrimSpace(d.FriendlyName), Model: strings.TrimSpace(d.Manufacturer + " " + d.ModelName), Kind: "DLNA", addr: addr, remote: r}
	if out.ID == "" {
		out.ID = at.String()
	}
	if out.Name == "" {
		out.Name = out.Model
	}
	return out, true
}

func init() {
	// goupnp reads the descriptions with a client of its own
	goupnp.HTTPClientDefault = newClient(func(a netip.Addr) bool { return System.Near(a) })
}

// service is a part of a device, with its actions.
type service struct {
	*goupnp.Service
	soap soap.SOAPClient
}

// call runs an action. in and out are structures of texts, named as UPnP does.
func (s *service) call(ctx context.Context, within time.Duration, action string, in, out any) error {
	if s == nil {
		return errors.New("the device does not have this service")
	}
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	var answered atomic.Bool
	err := s.soap.PerformActionCtx(context.WithValue(ctx, heard{}, &answered), s.ServiceType, action, in, out)
	if err == nil {
		return nil
	}
	err = fmt.Errorf("%s: %w", action, err)
	diag.Debugf("[television] %v", err)
	if !answered.Load() {
		return err
	}
	code := 0
	if fault := (*soap.SOAPFaultError)(nil); errors.As(err, &fault) {
		code = fault.Detail.UPnPError.Errorcode
	}
	return refusal{error: err, format: code == 714, unfound: code == 716}
}

// highest is the highest value that a variable takes, 100 when it is not said.
func (s *service) highest(ctx context.Context, name string) int {
	if s != nil {
		if about, err := s.RequestSCPDCtx(ctx); err == nil {
			for _, v := range about.StateVariables {
				if v.Name == name && v.AllowedValueRange != nil {
					if n, err := strconv.Atoi(strings.TrimSpace(v.AllowedValueRange.Maximum)); err == nil && n > 0 && n < 1<<16 {
						return n
					}
				}
			}
		}
	}
	return 100
}

// The time a device has for an action, and for the start of a video: it may ask whoever
// is in front of it for a permission.
const actionTime, startTime = 5 * time.Second, 30 * time.Second

// alone is what the actions without a parameter are given.
var alone = &struct{ InstanceID string }{"0"}

// renderer is the remote control of a DLNA device.
type renderer struct {
	transport, rendering, connection *service

	mu      sync.Mutex
	types   []string // those that it announces
	loudest int      // its highest volume
	key     string   // of the video that it is given
	named   bool     // it says that it plays it
	asks    int      // of the status
}

func (r *renderer) prepare(ctx context.Context, f mediainfo.Format) (served, error) {
	var info struct{ Sink string }
	_ = r.connection.call(ctx, actionTime, "GetProtocolInfo", nil, &info)
	loudest := r.rendering.highest(ctx, "Volume")
	r.mu.Lock()
	r.types, r.loudest = announced(info.Sink), loudest
	r.mu.Unlock()
	names := containers[f.Container].types
	mime := "video/mpeg"
	if len(names) > 0 {
		mime = names[0]
	}
	for _, name := range names { // as the device names it
		if slices.Contains(r.types, name) {
			mime = name
			break
		}
	}
	// the video can be read from any of its bytes, and is sent as it is read
	return served{mime: mime, features: "DLNA.ORG_OP=01;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=01700000000000000000000000000000", subtitles: ".srt"}, nil
}

// announced reads the types of a list of protocols: "http-get:*:video/mp4:DLNA.ORG_PN=…,…".
func announced(protocols string) (types []string) {
	for _, p := range strings.Split(protocols, ",") {
		if f := strings.Split(p, ":"); len(f) >= 3 && f[0] == "http-get" {
			types = append(types, strings.ToLower(strings.TrimSpace(f[2])))
		}
	}
	return types
}

// containers gives, for a format, the extension of its files and the types it is known
// by, the usual one first.
var containers = map[string]struct {
	ext   string
	types []string
}{
	"Matroska": {".mkv", []string{"video/x-matroska", "video/x-mkv", "video/matroska", "video/webm"}},
	"MP4":      {".mp4", []string{"video/mp4", "video/x-m4v", "video/quicktime"}},
	"AVI":      {".avi", []string{"video/x-msvideo", "video/avi", "video/msvideo", "video/x-avi", "video/x-divx", "video/divx"}},
	"MPEG":     {".mpg", []string{"video/mpeg", "video/mp2p"}},
	"MPEG-TS":  {".ts", []string{"video/mp2t", "video/vnd.dlna.mpeg-tts", "video/mpeg"}},
	"ASF":      {".wmv", []string{"video/x-ms-wmv", "video/x-ms-asf"}},
	"FLV":      {".flv", []string{"video/x-flv"}},
	"Ogg":      {".ogv", []string{"video/ogg"}},
}

func (r *renderer) load(ctx context.Context, m media) error {
	if st, err := r.state(ctx); err != nil {
		return err
	} else if st.State != Ended { // what it plays now
		_ = r.stop(ctx)
	}
	in := struct{ InstanceID, CurrentURI, CurrentURIMetaData string }{"0", m.video, didl(m)}
	if err := r.transport.call(ctx, startTime, "SetAVTransportURI", &in, nil); err != nil {
		return err
	}
	r.mu.Lock()
	r.key, r.named, r.asks = m.key, false, 0
	r.mu.Unlock()
	play := struct{ InstanceID, Speed string }{"0", "1"}
	for try := 0; ; try++ { // some take the address before they are ready to play it
		err := r.transport.call(ctx, startTime, "Play", &play, nil)
		if err == nil || try == 4 || !errors.As(err, new(refusal)) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Second):
		}
	}
}

// didl describes the video as UPnP does. The subtitle is written in the ways of the
// different makers: a file next to the other, Samsung's (sec) and Panasonic's (pv), which
// LG and others follow.
func didl(m media) string {
	var b strings.Builder
	b.WriteString(`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:sec="http://www.sec.co.kr/" xmlns:pv="http://www.pv.com/pvns/">`)
	b.WriteString(`<item id="0" parentID="-1" restricted="1"><dc:title>`)
	_ = xml.EscapeText(&b, []byte(m.title))
	b.WriteString(`</dc:title><upnp:class>object.item.videoItem.movie</upnp:class>`)
	fmt.Fprintf(&b, `<res protocolInfo="http-get:*:%s:%s" size="%d"`, m.mime, m.features, m.size)
	if m.duration > 0 {
		fmt.Fprintf(&b, ` duration="%s.000"`, hours(m.duration))
	}
	if m.subtitle != "" {
		fmt.Fprintf(&b, ` pv:subtitleFileType="SRT" pv:subtitleFileUri="%s"`, m.subtitle)
	}
	fmt.Fprintf(&b, `>%s</res>`, m.video)
	if m.subtitle != "" {
		fmt.Fprintf(&b, `<res protocolInfo="http-get:*:text/srt:*">%[1]s</res><sec:CaptionInfo sec:type="srt">%[1]s</sec:CaptionInfo><sec:CaptionInfoEx sec:type="srt">%[1]s</sec:CaptionInfoEx>`, m.subtitle)
	}
	b.WriteString(`</item></DIDL-Lite>`)
	return b.String()
}

// hours writes seconds as UPnP does: 1:02:03.
func hours(seconds float64) string {
	s := int(seconds)
	return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
}

// parseHours reads it, 0 when it is something else ("NOT_IMPLEMENTED").
func parseHours(s string) float64 {
	f := strings.Split(strings.TrimSpace(s), ":")
	if len(f) != 3 {
		return 0
	}
	h, err1 := strconv.ParseFloat(f[0], 64)
	m, err2 := strconv.ParseFloat(f[1], 64)
	sec, err3 := strconv.ParseFloat(f[2], 64)
	if v := h*3600 + m*60 + sec; err1 == nil && err2 == nil && err3 == nil && v >= 0 && v < 1e6 {
		return v
	}
	return 0
}

func (r *renderer) pause(ctx context.Context) error {
	return r.transport.call(ctx, actionTime, "Pause", alone, nil)
}

func (r *renderer) resume(ctx context.Context) error {
	in := struct{ InstanceID, Speed string }{"0", "1"}
	return r.transport.call(ctx, actionTime, "Play", &in, nil)
}

func (r *renderer) stop(ctx context.Context) error {
	return r.transport.call(ctx, actionTime, "Stop", alone, nil)
}

func (r *renderer) seek(ctx context.Context, seconds float64) error {
	in := struct{ InstanceID, Unit, Target string }{"0", "REL_TIME", hours(seconds)}
	return r.transport.call(ctx, actionTime, "Seek", &in, nil)
}

func (r *renderer) volume(ctx context.Context, percent int) error {
	r.mu.Lock()
	v := (percent*r.loudest + 50) / 100
	r.asks = 1 // it is not asked for at once
	r.mu.Unlock()
	in := struct{ InstanceID, Channel, DesiredVolume string }{"0", "Master", strconv.Itoa(v)}
	return r.rendering.call(ctx, actionTime, "SetVolume", &in, nil)
}

// state asks what the device does.
func (r *renderer) state(ctx context.Context) (report, error) {
	var info struct{ CurrentTransportState, CurrentTransportStatus string }
	if err := r.transport.call(ctx, actionTime, "GetTransportInfo", alone, &info); err != nil {
		return report{}, err
	}
	out := report{failed: info.CurrentTransportStatus == "ERROR_OCCURRED"}
	out.Volume = -1
	switch info.CurrentTransportState {
	case "PLAYING":
		out.State = Playing
	case "PAUSED_PLAYBACK":
		out.State = Paused
	case "STOPPED", "NO_MEDIA_PRESENT":
		out.State = Ended
	default: // TRANSITIONING, or a word of its maker
		out.State = Loading
	}
	return out, nil
}

func (r *renderer) status(ctx context.Context) (report, error) {
	out, err := r.state(ctx)
	if err != nil {
		return out, err
	}
	var at struct{ TrackURI, TrackDuration, RelTime string }
	if out.State != Ended && r.transport.call(ctx, actionTime, "GetPositionInfo", alone, &at) == nil {
		out.Position, out.Duration = parseHours(at.RelTime), parseHours(at.TrackDuration)
	}
	r.mu.Lock()
	// another remote control may start something else
	if strings.Contains(at.TrackURI, r.key) {
		r.named = true
	} else if at.TrackURI != "" && r.named {
		out.another = true
	}
	r.asks++
	volume, loudest := r.asks%5 == 1, r.loudest
	r.mu.Unlock()
	if volume && r.rendering != nil {
		var now struct{ CurrentVolume string }
		in := struct{ InstanceID, Channel string }{"0", "Master"}
		if r.rendering.call(ctx, actionTime, "GetVolume", &in, &now) == nil {
			if v, err := strconv.Atoi(strings.TrimSpace(now.CurrentVolume)); err == nil && loudest > 0 {
				out.Volume = min(max(v*100/loudest, 0), 100)
			}
		}
	}
	return out, nil
}

// rare are the codecs that many televisions do not read, the most likely first.
var rare = []struct{ part, name string }{
	{"audio", "DTS"}, {"audio", "TrueHD"}, {"video", "AV1"}, {"video", "VC-1"}, {"video", "MPEG-4"}, {"video", "VP9"}, {"video", "HEVC"},
	{"audio", "Opus"}, {"audio", "Vorbis"}, {"audio", "FLAC"},
}

func (r *renderer) unread(f mediainfo.Format) NotRead {
	r.mu.Lock()
	types := r.types
	r.mu.Unlock()
	known := containers[f.Container].types
	if len(types) > 0 && !slices.Contains(types, "*") && !slices.ContainsFunc(known, func(t string) bool { return slices.Contains(types, t) }) {
		return NotRead{Part: "container", Name: f.Container, Sure: true}
	}
	for _, c := range rare {
		if c.name == f.Audio && c.part == "audio" || c.name == f.Video && c.part == "video" {
			return NotRead{Part: c.part, Name: c.name}
		}
	}
	return NotRead{}
}

func (r *renderer) close() {}
