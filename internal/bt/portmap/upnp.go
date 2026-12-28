package portmap

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const methodUPnP = "UPnP"

// Limits of what is read from the network.
const (
	maxDescription = 256 << 10
	maxAnswer      = 64 << 10
	maxLocations   = 8
	maxListed      = 256 // openings of a router looked at
)

// Timings of the search.
const (
	searchTime  = 3 * time.Second
	requestTime = 6 * time.Second // a slow router
)

// Codes of the errors of a router (UPnP Device Architecture, WANIPConnection).
const (
	codeInvalidAction  = 401
	codeInvalidArgs    = 402
	codeActionFailed   = 501
	codeNotAuthorized  = 606
	codeNoSuchEntry    = 714
	codePermanentLease = 725
)

// fault is an error a router answers.
type fault int

func (f fault) Error() string { return fmt.Sprintf("refused (error %d)", int(f)) }

func isFault(err error, codes ...int) bool {
	var f fault
	return errors.As(err, &f) && slices.Contains(codes, int(f))
}

// igd is a router found by UPnP: the address and the kind of the service
// that opens the ports.
type igd struct {
	at      link
	control string
	service string
	public  bool
	client  *http.Client
	// permanent: this router only opens ports without a limit of time
	permanent bool
}

// ---------------------------------------------------------------------------
// The search of the router

// discover looks for the router by SSDP. Every device of the network may
// answer: only what comes from the router is read.
func discover(ctx context.Context, n Network, at link) (*igd, error) {
	ctx, cancel := context.WithTimeout(ctx, searchTime+2*requestTime)
	defer cancel()
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		// the network of the router; without it, the system chooses
		return c.Control(func(fd uintptr) { _ = sendFrom(fd, at.client.As4()) })
	}}
	pc, err := lc.ListenPacket(ctx, "udp4", netip.AddrPortFrom(at.client, 0).String())
	if err != nil {
		return nil, errSilent
	}
	conn := pc.(*net.UDPConn)
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { _ = conn.SetReadDeadline(time.Now()) })()

	search := func() {
		for _, target := range []string{
			"urn:schemas-upnp-org:device:InternetGatewayDevice:2", "urn:schemas-upnp-org:device:InternetGatewayDevice:1",
			"urn:schemas-upnp-org:service:WANIPConnection:1", "urn:schemas-upnp-org:service:WANPPPConnection:1", "upnp:rootdevice",
		} {
			packet := []byte("M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 2\r\nST: " + target + "\r\n\r\n")
			_, _ = conn.WriteToUDPAddrPort(packet, n.SSDP)
			// some firewalls only let the answer to a direct question in
			if direct := netip.AddrPortFrom(at.router, n.SSDP.Port()); direct != n.SSDP {
				_, _ = conn.WriteToUDPAddrPort(packet, direct)
			}
		}
	}
	search()
	begin := time.Now()
	again := begin.Add(time.Second)
	var seen []string
	buf := make([]byte, 4096)
	for len(seen) < maxLocations {
		until := begin.Add(searchTime)
		if !again.IsZero() {
			until = again
		}
		_ = conn.SetReadDeadline(until)
		if ctx.Err() != nil {
			return nil, errSilent
		}
		size, from, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && !ne.Timeout() && time.Now().Before(until) {
				continue // Windows reports here a packet that reached nobody
			}
			if ctx.Err() != nil || again.IsZero() {
				return nil, errSilent
			}
			again = time.Time{}
			search() // a packet may be lost
			continue
		}
		if from.Addr().Unmap() != at.router {
			continue
		}
		location := locationOf(buf[:size])
		if location == "" || slices.Contains(seen, location) {
			continue
		}
		seen = append(seen, location)
		if g := describe(ctx, at, location); g != nil {
			return g, nil
		}
	}
	return nil, errSilent
}

// locationOf reads the address of the description in an answer to a search.
func locationOf(answer []byte) string {
	lines := strings.Split(string(answer), "\n")
	if f := strings.Fields(lines[0]); len(f) < 2 || !strings.HasPrefix(f[0], "HTTP/1.") || f[1] != "200" {
		return ""
	}
	for _, l := range lines[1:] {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "location") {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// onRouter reports whether an address is one of the router, and not of
// another host it would send us to.
func onRouter(u *url.URL, router netip.Addr) bool {
	a, err := netip.ParseAddr(u.Hostname())
	return err == nil && u.Scheme == "http" && u.User == nil && a == router
}

// describe reads the description of a device: nil when it opens no port.
func describe(ctx context.Context, at link, location string) *igd {
	base, err := url.Parse(location)
	if err != nil || !onRouter(base, at.router) {
		return nil
	}
	dialer := &net.Dialer{Timeout: requestTime, LocalAddr: &net.TCPAddr{IP: at.client.AsSlice()}}
	client := &http.Client{
		Timeout: requestTime,
		// never the proxy of the system, never another address
		Transport:     &http.Transport{DialContext: dialer.DialContext, DisableKeepAlives: true, MaxResponseHeaderBytes: 16 << 10},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String(), nil)
	if err != nil {
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDescription))
	if err != nil || resp.StatusCode != http.StatusOK {
		return nil
	}
	// a router can have several connections, of which one is up
	var first *igd
	for _, s := range services(body) {
		ref, err := url.Parse(s.control)
		if err != nil {
			continue
		}
		u := base.ResolveReference(ref)
		if !onRouter(u, at.router) {
			continue
		}
		g := &igd{at: at, control: u.String(), service: s.kind, client: client}
		out, err := g.call(ctx, "GetExternalIPAddress")
		a, _ := netip.ParseAddr(out["NewExternalIPAddress"])
		if err == nil && a.Is4() && !a.IsUnspecified() {
			g.public = isPublic(a)
			return g
		}
		if first == nil && (err == nil || isFault(err, codeInvalidAction, codeActionFailed)) {
			first = g
			first.public = true // it does not say
		}
	}
	return first
}

// service opens the ports of a router.
type service struct{ kind, control string }

// services lists those of a description.
func services(body []byte) []service {
	var out []service
	var s *service
	d := decoder(body)
	field := ""
	for len(out) < 16 {
		t, err := d.Token()
		if err != nil {
			break
		}
		switch t := t.(type) {
		case xml.StartElement:
			field = t.Name.Local
			if field == "service" {
				s = &service{}
			}
		case xml.CharData:
			if s == nil {
				continue
			}
			switch field {
			case "serviceType":
				s.kind += strings.TrimSpace(string(t))
			case "controlURL":
				s.control += strings.TrimSpace(string(t))
			}
		case xml.EndElement:
			field = ""
			if t.Name.Local == "service" && s != nil {
				switch s.kind {
				case "urn:schemas-upnp-org:service:WANIPConnection:1", "urn:schemas-upnp-org:service:WANIPConnection:2", "urn:schemas-upnp-org:service:WANPPPConnection:1":
					if s.control != "" {
						out = append(out, *s)
					}
				}
				s = nil
			}
		}
	}
	return out
}

// decoder reads the XML of a router, often careless. encoding/xml never
// loads anything from outside the document.
func decoder(b []byte) *xml.Decoder {
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = false
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil } // what is read is ASCII
	return d
}

// ---------------------------------------------------------------------------
// The requests

// call sends a request to the service and gives the fields of its answer.
func (g *igd) call(ctx context.Context, action string, args ...[2]string) (map[string]string, error) {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0"?>` + "\r\n" + `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:` +
		action + ` xmlns:u="` + g.service + `">`)
	for _, a := range args {
		b.WriteString("<" + a[0] + ">")
		_ = xml.EscapeText(&b, []byte(a[1]))
		b.WriteString("</" + a[0] + ">")
	}
	b.WriteString("</u:" + action + "></s:Body></s:Envelope>\r\n")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.control, &b)
	if err != nil {
		return nil, errAnswer
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header["SOAPAction"] = []string{`"` + g.service + "#" + action + `"`} // the case some routers want
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, errSilent
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return nil, errSilent
	}
	return readAnswer(body, action)
}

// readAnswer reads the fields of an answer, or the error of the router.
func readAnswer(body []byte, action string) (map[string]string, error) {
	out := map[string]string{}
	answered, field, text, code := false, "", "", ""
	d := decoder(body)
	for {
		t, err := d.Token()
		if err != nil {
			break
		}
		switch t := t.(type) {
		case xml.StartElement:
			field, text = t.Name.Local, ""
			if field == action+"Response" {
				answered = true
			}
		case xml.CharData:
			text += string(t)
		case xml.EndElement:
			if t.Name.Local == field && field != "" {
				if field == "errorCode" {
					code = strings.TrimSpace(text)
				} else if answered && len(out) < 32 {
					out[field] = strings.TrimSpace(text)
				}
			}
			field, text = "", ""
		}
	}
	if n, err := strconv.Atoi(code); err == nil {
		return nil, fault(n)
	}
	if !answered {
		return nil, errAnswer
	}
	return out, nil
}

// entry is an opening of the router.
type entry struct {
	client      string
	inside      int
	enabled     bool
	description string
}

func entryOf(f map[string]string) entry {
	n, _ := strconv.Atoi(f["NewInternalPort"])
	return entry{client: f["NewInternalClient"], inside: n, enabled: f["NewEnabled"] != "0" && !strings.EqualFold(f["NewEnabled"], "false"),
		description: f["NewPortMappingDescription"]}
}

// lookup finds who has a port of the router; nil: nobody.
func (g *igd) lookup(ctx context.Context, protocol string, outside int) (*entry, error) {
	out, err := g.call(ctx, "GetSpecificPortMappingEntry",
		[2]string{"NewRemoteHost", ""}, [2]string{"NewExternalPort", strconv.Itoa(outside)}, [2]string{"NewProtocol", protocol})
	if err == nil {
		e := entryOf(out)
		return &e, nil
	}
	if isFault(err, codeNoSuchEntry) {
		return nil, nil
	}
	if !errors.As(err, new(fault)) {
		return nil, err
	}
	// some routers answer another error: their list tells
	for i := range maxListed {
		out, err := g.call(ctx, "GetGenericPortMappingEntry", [2]string{"NewPortMappingIndex", strconv.Itoa(i)})
		switch {
		case isFault(err, codeInvalidAction, codeNotAuthorized):
			return nil, err // nothing tells whose port it is
		case errors.As(err, new(fault)):
			return nil, nil // the end of the list
		case err != nil:
			return nil, err
		}
		if out["NewExternalPort"] == strconv.Itoa(outside) && strings.EqualFold(out["NewProtocol"], protocol) {
			e := entryOf(out)
			return &e, nil
		}
	}
	return nil, errAnswer
}

// add asks for an opening, for a limited time when the router can.
func (g *igd) add(ctx context.Context, protocol string, outside, inside int) (permanent bool, err error) {
	ask := func(d time.Duration) error {
		_, err := g.call(ctx, "AddPortMapping",
			[2]string{"NewRemoteHost", ""}, [2]string{"NewExternalPort", strconv.Itoa(outside)}, [2]string{"NewProtocol", protocol},
			[2]string{"NewInternalPort", strconv.Itoa(inside)}, [2]string{"NewInternalClient", g.at.client.String()}, [2]string{"NewEnabled", "1"},
			[2]string{"NewPortMappingDescription", description}, [2]string{"NewLeaseDuration", strconv.Itoa(int(d.Seconds()))})
		return err
	}
	if !g.permanent {
		err := ask(lease)
		if !isFault(err, codePermanentLease, codeInvalidArgs, codeActionFailed) {
			return false, err
		}
		g.permanent = isFault(err, codePermanentLease) // the others say it badly, or mean something else
	}
	return true, ask(0)
}

func (g *igd) delete(ctx context.Context, protocol string, outside int) error {
	_, err := g.call(ctx, "DeletePortMapping",
		[2]string{"NewRemoteHost", ""}, [2]string{"NewExternalPort", strconv.Itoa(outside)}, [2]string{"NewProtocol", protocol})
	if isFault(err, codeNoSuchEntry) {
		return nil
	}
	return err
}

// ---------------------------------------------------------------------------
// The method

type upnp struct {
	m  *Mapper
	at link
}

func (*upnp) name() string { return methodUPnP }

func (u *upnp) open(ctx context.Context, want Ports, numbers []int) (granted, error) {
	known := u.m.upnp != nil && u.m.upnp.at == u.at
	if !known {
		g, err := discover(ctx, u.m.net, u.at)
		if err != nil {
			return granted{}, err
		}
		u.m.upnp = g
	}
	g, err := u.openAny(ctx, want, numbers)
	if known && errors.Is(err, errSilent) && ctx.Err() == nil {
		// the router started again elsewhere
		u.m.upnp = nil
		return u.open(ctx, want, numbers)
	}
	return g, err
}

// openAny opens the ports at the first number that the router accepts.
func (u *upnp) openAny(ctx context.Context, want Ports, numbers []int) (granted, error) {
	g := u.m.upnp
	err := errTaken
	for _, n := range numbers {
		var made []opening
		err = want.each(func(protocol string, inside int) error {
			o, err := u.openPort(ctx, g, protocol, n, inside)
			if o != nil {
				made = append(made, *o)
			}
			return err
		})
		if err == nil {
			return granted{outside: n, lease: lease, public: g.public}, nil
		}
		for _, o := range made { // both protocols have the same number, or none
			if u.remove(ctx, o) == nil {
				u.m.forget(o)
			}
		}
		if !errors.Is(err, errTaken) && !errors.As(err, new(fault)) {
			break
		}
	}
	return granted{}, err
}

// openPort opens or renews a port. It gives the opening when it is new, even
// if the answer is lost. A port that already leads to us by an opening that
// is not ours is left as it is.
func (u *upnp) openPort(ctx context.Context, g *igd, protocol string, outside, inside int) (*opening, error) {
	e, err := g.lookup(ctx, protocol, outside)
	if err != nil {
		return nil, err
	}
	if e != nil {
		leadsToUs := e.client == u.at.client.String() && e.inside == inside
		if leadsToUs && e.description != description && e.enabled {
			return nil, nil // made by the user
		}
		if !leadsToUs || e.description != description {
			return nil, errTaken
		}
	}
	o := opening{Method: methodUPnP, Router: u.at.router, Client: u.at.client, Protocol: protocol, Inside: inside, Outside: outside, Permanent: g.permanent}
	u.m.note(o)
	permanent, err := g.add(ctx, protocol, outside, inside)
	switch {
	case err == nil && permanent != o.Permanent:
		o.Permanent = permanent
		u.m.note(o)
	case errors.As(err, new(fault)) && e == nil: // refused: nothing was opened
		u.m.forget(o)
		return nil, err
	}
	if e != nil {
		return nil, err
	}
	return &o, err
}

// remove withdraws an opening, unless its port now belongs to another.
func (u *upnp) remove(ctx context.Context, o opening) error {
	g := u.m.upnp
	if g == nil || g.at.router != o.Router {
		return errSilent
	}
	e, err := g.lookup(ctx, o.Protocol, o.Outside)
	if err != nil {
		return err
	}
	if e == nil || e.description != description || e.client != o.Client.String() || e.inside != o.Inside {
		return nil
	}
	return g.delete(ctx, o.Protocol, o.Outside)
}
