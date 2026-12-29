// Package casttest has devices for the tests of internal/cast, on the loopback address: a
// DLNA television.
package casttest

import (
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"cinearr/internal/cast"
)

// Television is a DLNA television. Its fields are set before it starts, or changed with
// Do.
type Television struct {
	Name string
	// Types are the protocols that it announces, "" for any.
	Types string
	// Refuse gives the UPnP error that it answers to an action; 403 is that of the web,
	// without a word.
	Refuse map[string]int
	// Deaf does not come for the video, Unable comes and does not play it, and Lost does
	// not say where it is in the video.
	Deaf, Unable, Lost bool
	// Seconds is the duration of the videos, and Speed the seconds that pass in one.
	Seconds, Speed float64
	Loudest        int // its highest volume, 100 when it is 0

	mu       sync.Mutex
	packets  int
	actions  []string
	uri      string
	didl     string
	state    string
	at       float64   // position when it was last changed
	since    time.Time // then
	volume   int
	read     []byte
	answer   http.Header // of the video
	subtitle string
	web      *httptest.Server
	ssdp     *net.UDPConn
}

// Start starts the television; Network leads to it.
func (t *Television) Start() error {
	t.Name, t.Seconds, t.Speed = orDefault(t.Name, "Salon & co"), orDefault(t.Seconds, 5400), orDefault(t.Speed, 1)
	t.state, t.volume = "NO_MEDIA_PRESENT", 10
	if t.Loudest == 0 {
		t.Loudest = 100
	}
	var err error
	if t.ssdp, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}); err != nil {
		return err
	}
	t.web = httptest.NewServer(http.HandlerFunc(t.serve))
	go t.search()
	return nil
}

func orDefault[T comparable](v, def T) T {
	var zero T
	if v == zero {
		return def
	}
	return v
}

// Off is a television that is switched off, or unplugged.
func (t *Television) Off() {
	t.web.CloseClientConnections()
	t.web.Close()
	_ = t.ssdp.Close()
}

// Network is that of a computer that is next to the television, where the time flies.
func (t *Television) Network() cast.Network {
	return cast.Network{
		Addresses: func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil },
		SSDP:      t.ssdp.LocalAddr().String(),
		Near:      func(a netip.Addr) bool { return a.IsLoopback() },
		Second:    30 * time.Millisecond,
	}
}

// Do changes the television while it runs.
func (t *Television) Do(change func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	change()
}

// Packets is the number of requests that came, those of the searches included.
func (t *Television) Packets() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.packets
}

// Actions are the actions asked for, those that only read left out.
func (t *Television) Actions() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.actions)
}

// Given is what the television was given: the address of the video, its description, what
// it read of it with the headers of the answer, and the subtitle.
func (t *Television) Given() (uri, didl string, video []byte, answer http.Header, subtitle string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.uri, t.didl, slices.Clone(t.read), t.answer.Clone(), t.subtitle
}

// Shows is the state of the television, its position and its volume.
func (t *Television) Shows() (state string, seconds float64, volume int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.state, t.position(), t.volume
}

// Press is a button of its own remote control: STOPPED, PAUSED_PLAYBACK, PLAYING.
func (t *Television) Press(state string) { t.Do(func() { t.set(state) }) }

// Take makes it play something else, for another remote control.
func (t *Television) Take(uri string) { t.Do(func() { t.uri = uri; t.set("PLAYING") }) }

func (t *Television) position() float64 {
	if t.state == "PLAYING" {
		return min(t.at+time.Since(t.since).Seconds()*t.Speed, t.Seconds)
	}
	return t.at
}

func (t *Television) set(state string) {
	t.at, t.since, t.state = t.position(), time.Now(), state
}

func (t *Television) search() {
	b := make([]byte, 2048)
	for {
		n, from, err := t.ssdp.ReadFromUDPAddrPort(b)
		if err != nil {
			return
		}
		t.Do(func() { t.packets++ })
		if !strings.HasPrefix(string(b[:n]), "M-SEARCH * HTTP/1.1") || !strings.Contains(string(b[:n]), "device:MediaRenderer:1") {
			continue
		}
		for _, at := range []string{"http://192.0.2.1/far.xml", "http://127.0.0.1:1/nobody.xml", t.web.URL + "/router.xml", t.web.URL + "/dmr.xml"} {
			_, _ = t.ssdp.WriteToUDPAddrPort([]byte("HTTP/1.1 200 OK\r\nCACHE-CONTROL: max-age=1800\r\nEXT:\r\nLOCATION: "+at+"\r\nST: urn:schemas-upnp-org:device:MediaRenderer:1\r\nUSN: "+at+"\r\n\r\n"), from)
		}
	}
}

const description = `<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0"><specVersion><major>1</major><minor>0</minor></specVersion><device>
<deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType><friendlyName>%s</friendlyName>
<manufacturer>Maker</manufacturer><modelName>TV 1</modelName><UDN>uuid:%s</UDN><serviceList>%s</serviceList></device></root>`

func (t *Television) serve(w http.ResponseWriter, r *http.Request) {
	t.Do(func() { t.packets++ })
	switch r.URL.Path {
	case "/dmr.xml":
		var services string
		for _, s := range []string{"RenderingControl", "ConnectionManager", "AVTransport"} {
			services += fmt.Sprintf(`<service><serviceType>urn:schemas-upnp-org:service:%[1]s:1</serviceType><SCPDURL>/%[1]s.xml</SCPDURL><controlURL>ctl/%[1]s</controlURL></service>`, s)
		}
		fmt.Fprintf(w, description, html.EscapeString(t.Name), "tv", services)
	case "/router.xml": // another thing that answers any search
		fmt.Fprintf(w, description, "Router", "router", "")
	case "/RenderingControl.xml":
		fmt.Fprintf(w, `<scpd xmlns="urn:schemas-upnp-org:service-1-0"><serviceStateTable><stateVariable><name>Volume</name><dataType>ui2</dataType><allowedValueRange><minimum>0</minimum><maximum>%d</maximum></allowedValueRange></stateVariable></serviceStateTable></scpd>`, t.Loudest)
	case "/ctl/RenderingControl", "/ctl/ConnectionManager", "/ctl/AVTransport":
		t.act(w, r)
	default:
		http.NotFound(w, r)
	}
}

var argument = regexp.MustCompile(`<(\w+)>([^<]*)</`)

func (t *Television) act(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	service, action, _ := strings.Cut(strings.Trim(r.Header.Get("SOAPACTION"), `"`), "#")
	in := map[string]string{}
	for _, m := range argument.FindAllStringSubmatch(string(body), -1) {
		in[m[1]] = html.UnescapeString(m[2])
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !strings.HasPrefix(action, "Get") {
		t.actions = append(t.actions, strings.TrimSpace(action+" "+in["Target"]+in["DesiredVolume"]))
	}
	if t.state == "PLAYING" && t.position() >= t.Seconds {
		t.set("STOPPED")
	}
	code, out := t.Refuse[action], ""
	switch {
	case code != 0:
	case action == "GetProtocolInfo":
		out = "<Source></Source><Sink>" + orDefault(t.Types, "http-get:*:*:*") + "</Sink>"
	case action == "SetAVTransportURI":
		t.uri, t.didl, t.at, t.state = in["CurrentURI"], in["CurrentURIMetaData"], 0, "STOPPED"
		t.read, t.answer, t.subtitle = nil, nil, ""
	case action == "Play" && t.uri == "":
		code = 716
	case action == "Play" && t.state == "PAUSED_PLAYBACK":
		t.set("PLAYING")
	case action == "Play":
		t.set("TRANSITIONING")
		go t.open(t.uri, t.didl)
	case action == "Pause":
		t.set("PAUSED_PLAYBACK")
	case action == "Stop":
		t.set("STOPPED")
	case action == "Seek":
		t.at, t.since = seconds(in["Target"]), time.Now()
	case action == "SetVolume":
		t.volume, _ = strconv.Atoi(in["DesiredVolume"])
	case action == "GetVolume":
		out = fmt.Sprintf("<CurrentVolume>%d</CurrentVolume>", t.volume)
	case action == "GetTransportInfo":
		out = "<CurrentTransportState>" + t.state + "</CurrentTransportState><CurrentTransportStatus>OK</CurrentTransportStatus><CurrentSpeed>1</CurrentSpeed>"
	case action == "GetPositionInfo" && t.Lost:
		out = "<Track>0</Track><TrackDuration>NOT_IMPLEMENTED</TrackDuration><TrackURI></TrackURI><RelTime>NOT_IMPLEMENTED</RelTime>"
	case action == "GetPositionInfo":
		out = fmt.Sprintf("<Track>1</Track><TrackDuration>%s</TrackDuration><TrackURI>%s</TrackURI><RelTime>%s</RelTime><RelCount>NOT_IMPLEMENTED</RelCount>",
			hours(t.Seconds), html.EscapeString(t.uri), hours(t.position()))
	default:
		code = 401
	}
	if code == http.StatusForbidden {
		w.WriteHeader(code)
		return
	}
	if code != 0 {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprintf(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>%d</errorCode><errorDescription>No</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`, code)
		return
	}
	fmt.Fprintf(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:%[1]sResponse xmlns:u="%[2]s">%[3]s</u:%[1]sResponse></s:Body></s:Envelope>`, action, service, out)
}

// open reads the video that it was given, and its subtitle, as a television does.
func (t *Television) open(uri, didl string) {
	t.mu.Lock()
	deaf, unable := t.Deaf, t.Unable
	t.mu.Unlock()
	if deaf {
		return
	}
	get := func(at string) ([]byte, http.Header) {
		r, err := http.NewRequest(http.MethodGet, at, nil)
		if err != nil {
			return nil, nil
		}
		r.Header.Set("Range", "bytes=0-")
		r.Header.Set("getcontentFeatures.dlna.org", "1")
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			return nil, nil
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return b, resp.Header
	}
	b, header := get(uri)
	var item struct {
		Subtitle string `xml:"item>CaptionInfoEx"`
	}
	_ = xml.Unmarshal([]byte(didl), &item)
	var subtitle []byte
	if item.Subtitle != "" {
		subtitle, _ = get(item.Subtitle)
	}
	t.Do(func() {
		t.read, t.answer, t.subtitle = b, header, string(subtitle)
		if t.state == "TRANSITIONING" {
			t.set(map[bool]string{false: "PLAYING", true: "STOPPED"}[unable || len(b) == 0])
		}
	})
}

func hours(s float64) string {
	return fmt.Sprintf("%02d:%02d:%02d", int(s)/3600, int(s)/60%60, int(s)%60)
}

func seconds(s string) float64 {
	d, _ := time.ParseDuration(strings.Replace(strings.Replace(s, ":", "h", 1), ":", "m", 1) + "s")
	return d.Seconds()
}
