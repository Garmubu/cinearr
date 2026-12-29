package cast

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/hashicorp/mdns"
)

// Network is what the search and the devices use of the network; the tests replace it.
type Network struct {
	// Addresses are those of this computer on the networks where devices are searched,
	// and its interfaces there.
	Addresses func() ([]netip.Addr, []net.Interface, error)
	// SSDP is where the DLNA devices listen, and MDNS asks for the Chromecasts of a
	// network.
	SSDP string
	MDNS func(context.Context, *net.Interface) ([]*mdns.ServiceEntry, error)
	// Near tells an address of the local network: no other one is ever reached.
	Near func(netip.Addr) bool
	// Second is the unit of the delays of a playback.
	Second time.Duration
}

// System is the network of this computer.
var System = Network{
	Addresses: addresses,
	SSDP:      "239.255.255.250:1900",
	MDNS:      queryMDNS,
	Near:      func(a netip.Addr) bool { return a.IsPrivate() || a.IsLinkLocalUnicast() },
	Second:    time.Second,
}

// addresses are the IPv4 addresses of the interfaces that are up.
func addresses() (out []netip.Addr, on []net.Interface, err error) {
	list, err := net.Interfaces()
	if err != nil {
		return nil, nil, err
	}
	for _, i := range list {
		if i.Flags&(net.FlagUp|net.FlagMulticast) != net.FlagUp|net.FlagMulticast || i.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		of, _ := i.Addrs()
		n := len(out)
		for _, a := range of {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() {
				out = append(out, p.Addr())
			}
		}
		if len(out) > n {
			on = append(on, i)
		}
	}
	return out, on, nil
}

// maxAnswer is the longest answer of a device that is read.
const maxAnswer = 1 << 20

var errFar = errors.New("not an address of the local network")

// newClient is an HTTP client for the devices: it reaches the addresses that near
// accepts, directly, follows no redirection and does not read an endless answer. The
// time of a request is that of its context.
func newClient(near func(netip.Addr) bool) *http.Client {
	dialer := &net.Dialer{Timeout: 4 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		if to, err := netip.ParseAddrPort(address); err != nil || !near(to.Addr().Unmap()) {
			return errFar
		}
		return nil
	}}
	return &http.Client{
		// a television may close a connection without a word: each request has its own
		Transport:     listener{&http.Transport{DialContext: dialer.DialContext, DisableKeepAlives: true, DisableCompression: true}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// listener cuts the answers after maxAnswer, and notes that there is one.
type listener struct{ next http.RoundTripper }

// heard is, in the context of a request, a *atomic.Bool that becomes true once the device
// answers, whatever it says.
type heard struct{}

func (t listener) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	if h, ok := r.Context().Value(heard{}).(*atomic.Bool); ok {
		h.Store(true)
	}
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.LimitReader(resp.Body, maxAnswer), resp.Body}
	return resp, nil
}
