// Package portmaptest is a router for the tests of the opening of the ports:
// UPnP, NAT-PMP and PCP, on the loopback address.
package portmaptest

import (
	"encoding/binary"
	"fmt"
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

	"cinearr/internal/bt/portmap"
)

// Entry is an opening of the router.
type Entry struct {
	Client      string
	Inside      int
	Description string
	Lease       int
	Nonce       string // of PCP
}

// Router is a router; its fields are set before it starts, or changed with
// Do.
type Router struct {
	UPnP, PMP, PCP bool // what it offers
	External       string
	OnlyPermanent  bool // UPnP error 725 for a limited time
	Refuse         int  // error answered to every opening
	NoLookup       bool // the search of an entry answers an error: only the list tells
	Garbage        bool // answers what nobody can read
	Slow           time.Duration
	Version        int // of WANIPConnection

	mu      sync.Mutex
	entries map[string]Entry // "TCP 51420"
	packets int
	adds    int
	web     *httptest.Server
	ssdp    *net.UDPConn
	pmp     *net.UDPConn
	route   bool
	client  netip.Addr
}

// Loopback is the address of the router and of its only computer.
var Loopback = netip.AddrFrom4([4]byte{127, 0, 0, 1})

// Start starts the router; Network leads to it.
func (r *Router) Start() error {
	if r.External == "" {
		r.External = "203.0.113.7"
	}
	r.entries, r.route, r.client = map[string]Entry{}, true, Loopback
	r.web = httptest.NewServer(http.HandlerFunc(r.serve))
	var err error
	listen := func() (c *net.UDPConn) {
		if err == nil {
			c, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		}
		return c
	}
	r.ssdp, r.pmp = listen(), listen()
	if err != nil {
		return err
	}
	go r.read(r.ssdp, r.answerSearch)
	go r.read(r.pmp, r.answerPMP)
	return nil
}

// Close stops the router.
func (r *Router) Close() { r.web.Close(); r.ssdp.Close(); r.pmp.Close() }

// Network is what a computer behind this router sees.
func (r *Router) Network() portmap.Network {
	return portmap.Network{
		Route: func() (netip.Addr, netip.Addr, bool) {
			r.mu.Lock()
			defer r.mu.Unlock()
			return Loopback, r.client, r.route
		},
		SSDP: r.ssdp.LocalAddr().(*net.UDPAddr).AddrPort(), PMP: r.pmp.LocalAddr().(*net.UDPAddr).AddrPort().Port(),
	}
}

// Do changes the router while it runs.
func (r *Router) Do(change func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	change()
}

// Plug connects or disconnects the computer.
func (r *Router) Plug(on bool) { r.Do(func() { r.route = on }) }

// Put adds an opening of somebody else.
func (r *Router) Put(protocol string, outside int, e Entry) {
	r.Do(func() { r.entries[key(protocol, outside)] = e })
}

// Forget empties the list, as a router that starts again.
func (r *Router) Forget() { r.Do(func() { r.entries = map[string]Entry{} }) }

// Entry gives the opening of a port.
func (r *Router) Entry(protocol string, outside int) (Entry, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[key(protocol, outside)]
	return e, ok
}

// Leads reports that both protocols of a port lead to a port of the
// computer.
func (r *Router) Leads(outside, inside int) bool {
	t, ok1 := r.Entry("TCP", outside)
	u, ok2 := r.Entry("UDP", outside)
	return ok1 && ok2 && t.Inside == inside && u.Inside == inside && t.Client == "127.0.0.1" && u.Client == "127.0.0.1"
}

// Count gives the number of openings, of requests received and of openings
// asked for.
func (r *Router) Count() (entries, packets, adds int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.entries), r.packets, r.adds
}

func key(protocol string, port int) string { return protocol + " " + strconv.Itoa(port) }

func (r *Router) read(c *net.UDPConn, answer func([]byte) [][]byte) {
	buf := make([]byte, 2048)
	for {
		n, from, err := c.ReadFromUDPAddrPort(buf)
		if err != nil {
			if strings.Contains(err.Error(), "closed") {
				return
			}
			continue
		}
		r.mu.Lock()
		r.packets++
		out := answer(buf[:n])
		if r.Garbage {
			out = [][]byte{{}, []byte("\xff\x00"), []byte(strings.Repeat("HTTP/1.1 200 OK\r\nLOCATION\r\n", 60)), []byte("HTTP/1.1 200 OK\r\nLOCATION: http://192.0.2.1/x.xml\r\n\r\n"),
				[]byte("HTTP/1.1 200 OK\r\nLOCATION: " + r.web.URL + "/garbage\r\n\r\n"), make([]byte, 5), append([]byte{0, 128}, make([]byte, 3)...)}
		}
		r.mu.Unlock()
		for _, b := range out {
			_, _ = c.WriteToUDPAddrPort(b, from)
		}
	}
}

func (r *Router) answerSearch(b []byte) [][]byte {
	if !r.UPnP || !strings.Contains(string(b), "ssdp:discover") || !strings.Contains(string(b), "InternetGatewayDevice:1") {
		return nil
	}
	return [][]byte{
		// another device answers too: its description is elsewhere
		[]byte("HTTP/1.1 200 OK\r\nLOCATION: http://192.0.2.1:80/tv.xml\r\nST: upnp:rootdevice\r\n\r\n"),
		[]byte("HTTP/1.1 200 OK\r\nCACHE-CONTROL: max-age=120\r\nLocation: " + r.web.URL + "/desc.xml\r\nST: urn:schemas-upnp-org:device:InternetGatewayDevice:1\r\n\r\n"),
	}
}

const descriptionXML = `<?xml version="1.0"?>
<!DOCTYPE root [<!ENTITY file SYSTEM "file:///etc/passwd">]>
<root xmlns="urn:schemas-upnp-org:device-1-0"><URLBase>http://192.0.2.9/</URLBase><device>
<deviceType>urn:schemas-upnp-org:device:InternetGatewayDevice:1</deviceType><friendlyName>Router &file; & co</friendlyName>
<serviceList><service><serviceType>urn:schemas-upnp-org:service:Layer3Forwarding:1</serviceType><controlURL>/ctl/L3F</controlURL></service></serviceList>
<deviceList><device><deviceList><device><serviceList>
<service><serviceType>urn:schemas-upnp-org:service:WANPPPConnection:1</serviceType><controlURL>/ctl/down</controlURL></service>
<service><serviceType>urn:schemas-upnp-org:service:WANIPConnection:%d</serviceType><controlURL>http://192.0.2.9/ctl/IPConn</controlURL></service>
<service><serviceType>urn:schemas-upnp-org:service:WANIPConnection:%d</serviceType><controlURL>/ctl/IPConn</controlURL></service>
</serviceList></device></deviceList></device></deviceList></device></root>`

var (
	action = regexp.MustCompile(`#(\w+)"`)
	field  = regexp.MustCompile(`<(New\w+)>([^<]*)</`)
)

func (r *Router) serve(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	slow, garbage := r.Slow, r.Garbage
	r.packets++
	r.mu.Unlock()
	select {
	case <-time.After(slow):
	case <-req.Context().Done():
		return
	}
	if garbage {
		_, _ = io.WriteString(w, "<html><service><serviceType>"+strings.Repeat("A", 1<<20))
		return
	}
	version := max(r.Version, 1)
	if req.URL.Path == "/desc.xml" {
		fmt.Fprintf(w, descriptionXML, version, version)
		return
	}
	body, _ := io.ReadAll(req.Body)
	name := action.FindStringSubmatch(req.Header.Get("SOAPAction"))
	if name == nil || !strings.HasPrefix(req.URL.Path, "/ctl/") {
		http.NotFound(w, req)
		return
	}
	f := map[string]string{}
	for _, m := range field.FindAllStringSubmatch(string(body), -1) {
		f[m[1]] = m[2]
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out, code := r.soap(name[1], f, req.URL.Path == "/ctl/down")
	if code != 0 {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprintf(w, `<?xml version="1.0" encoding="ISO-8859-1"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>%d</errorCode><errorDescription>no</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`, code)
		return
	}
	fmt.Fprintf(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:%sResponse xmlns:u="x">`, name[1])
	for k, v := range out {
		fmt.Fprintf(w, "<%s>%s</%s>", k, v, k)
	}
	fmt.Fprintf(w, "</u:%sResponse></s:Body></s:Envelope>", name[1])
}

func (r *Router) soap(name string, f map[string]string, down bool) (map[string]string, int) {
	if down {
		if name == "GetExternalIPAddress" {
			return map[string]string{"NewExternalIPAddress": "0.0.0.0"}, 0
		}
		return nil, 501
	}
	port, _ := strconv.Atoi(f["NewExternalPort"])
	k := key(f["NewProtocol"], port)
	fields := func(k string, e Entry) map[string]string {
		protocol, outside, _ := strings.Cut(k, " ")
		return map[string]string{"NewExternalPort": outside, "NewProtocol": protocol, "NewInternalPort": strconv.Itoa(e.Inside), "NewInternalClient": e.Client,
			"NewEnabled": "1", "NewPortMappingDescription": e.Description, "NewLeaseDuration": strconv.Itoa(e.Lease)}
	}
	switch name {
	case "GetExternalIPAddress":
		return map[string]string{"NewExternalIPAddress": r.External}, 0
	case "GetSpecificPortMappingEntry":
		e, ok := r.entries[k]
		switch {
		case r.NoLookup:
			return nil, 501
		case !ok:
			return nil, 714
		}
		return fields(k, e), 0
	case "GetGenericPortMappingEntry":
		keys := make([]string, 0, len(r.entries))
		for k := range r.entries {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		i, _ := strconv.Atoi(f["NewPortMappingIndex"])
		if i >= len(keys) {
			return nil, 713
		}
		return fields(keys[i], r.entries[keys[i]]), 0
	case "AddPortMapping":
		r.adds++
		lease, _ := strconv.Atoi(f["NewLeaseDuration"])
		inside, _ := strconv.Atoi(f["NewInternalPort"])
		switch {
		case r.Refuse != 0:
			return nil, r.Refuse
		case lease != 0 && r.OnlyPermanent:
			return nil, 725
		}
		// as the careless routers do, the entry of another is replaced
		r.entries[k] = Entry{Client: f["NewInternalClient"], Inside: inside, Description: f["NewPortMappingDescription"], Lease: lease}
		return nil, 0
	case "DeletePortMapping":
		if _, ok := r.entries[k]; !ok {
			return nil, 714
		}
		delete(r.entries, k)
		return nil, 0
	}
	return nil, 401
}

// answerPMP answers NAT-PMP and PCP, on the same port.
func (r *Router) answerPMP(b []byte) [][]byte {
	switch {
	case len(b) == 60 && b[0] == 2:
		return r.answerPCP(b)
	case len(b) < 2 || b[0] != 0 || !r.PMP && !r.PCP:
		return nil
	case !r.PMP:
		return [][]byte{{2, 128 | b[1], 0, 1, 0, 0, 0, 0}} // speaks PCP only
	}
	external := netip.MustParseAddr(r.External).As4()
	if b[1] == 0 {
		return [][]byte{append([]byte{0, 128, 0, 0, 0, 0, 0, 1}, external[:]...)}
	}
	if len(b) != 12 {
		return nil
	}
	protocol := map[byte]string{1: "UDP", 2: "TCP"}[b[1]]
	out := append([]byte{0, 128 | b[1], 0, 0, 0, 0, 0, 1}, b[4:12]...)
	if r.Refuse != 0 {
		out[3] = byte(r.Refuse)
		return [][]byte{out}
	}
	n := r.grant(protocol, int(binary.BigEndian.Uint16(b[4:])), int(binary.BigEndian.Uint16(b[6:])), int(binary.BigEndian.Uint32(b[8:])), "")
	binary.BigEndian.PutUint16(out[10:], uint16(n))
	return [][]byte{out}
}

func (r *Router) answerPCP(b []byte) [][]byte {
	if !r.PCP {
		if r.PMP {
			return [][]byte{{0, 128 | b[1], 0, 1, 0, 0, 0, 0}}
		}
		return nil
	}
	out := slices.Clone(b)
	out[1] = 0x81
	out[3] = byte(r.Refuse)
	protocol := map[byte]string{17: "UDP", 6: "TCP"}[b[36]]
	inside, nonce := int(binary.BigEndian.Uint16(b[40:])), string(b[24:36])
	for _, e := range r.entries {
		if e.Client == "127.0.0.1" && e.Inside == inside && e.Nonce != "" && e.Nonce != nonce {
			out[3] = 2 // the opening of another program
		}
	}
	if out[3] != 0 {
		return [][]byte{out}
	}
	n := r.grant(protocol, inside, int(binary.BigEndian.Uint16(b[42:])), int(binary.BigEndian.Uint32(b[4:])), nonce)
	binary.BigEndian.PutUint16(out[42:], uint16(n))
	external := netip.MustParseAddr(r.External).As16()
	copy(out[44:], external[:])
	return [][]byte{out}
}

// grant opens a port, or another when it is taken; a time of 0 closes it.
func (r *Router) grant(protocol string, inside, outside, lease int, nonce string) int {
	for k, e := range r.entries {
		p, n, _ := strings.Cut(k, " ")
		if p == protocol && e.Client == "127.0.0.1" && e.Inside == inside {
			if lease == 0 {
				delete(r.entries, k)
				return 0
			}
			outside, _ = strconv.Atoi(n) // renewed at its number
			delete(r.entries, k)
			break
		}
	}
	if lease == 0 {
		return 0
	}
	r.adds++
	for {
		if _, taken := r.entries[key(protocol, outside)]; !taken {
			break
		}
		outside++
	}
	r.entries[key(protocol, outside)] = Entry{Client: "127.0.0.1", Inside: inside, Lease: lease, Nonce: nonce}
	return outside
}
