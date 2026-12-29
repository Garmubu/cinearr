package bt

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/i18n"
	"cinearr/internal/proxy"
	"cinearr/internal/torrent"
)

// announceRequest is what a tracker is told.
type announceRequest struct {
	hash, peerID               [20]byte
	port                       int
	uploaded, downloaded, left int64
	event                      string // "", started, completed, stopped
	numWant                    int
}

// announceResult is what a tracker answers.
type announceResult struct {
	interval          time.Duration
	peers             []string
	seeders, leechers int
}

// errUDPProxy: the UDP trackers are not asked through the proxy (SOCKS5
// UDP is rarely offered by VPN services): asking them directly would show
// the real address.
var errUDPProxy error = userError("UDP tracker skipped: the downloads go through the proxy")

// userError is an error the user reads, translated when it is shown.
type userError string

func (e userError) Error() string { return i18n.T(string(e)) }

// announce asks a tracker for peers.
func announce(ctx context.Context, px proxy.Settings, tracker string, r announceRequest) (res announceResult, err error) {
	defer func() {
		if e := recover(); e != nil { // as a last resort, for its answer
			res, err = announceResult{}, i18n.New("invalid tracker answer")
		}
	}()
	u, err := url.Parse(tracker)
	if err != nil {
		return announceResult{}, err
	}
	switch u.Scheme {
	case "http", "https":
		return announceHTTP(ctx, px, u, r)
	case "udp":
		if px.URL() != nil {
			return announceResult{}, errUDPProxy
		}
		return announceUDP(ctx, u.Host, r)
	}
	return announceResult{}, i18n.Errorf("unsupported tracker %q", u.Scheme)
}

func announceHTTP(ctx context.Context, px proxy.Settings, u *url.URL, r announceRequest) (announceResult, error) {
	q := "info_hash=" + url.QueryEscape(string(r.hash[:])) + "&peer_id=" + url.QueryEscape(string(r.peerID[:])) +
		"&port=" + strconv.Itoa(r.port) + "&uploaded=" + strconv.FormatInt(r.uploaded, 10) +
		"&downloaded=" + strconv.FormatInt(r.downloaded, 10) + "&left=" + strconv.FormatInt(r.left, 10) +
		"&compact=1&no_peer_id=1&numwant=" + strconv.Itoa(r.numWant)
	if r.event != "" {
		q += "&event=" + r.event
	}
	if u.RawQuery != "" {
		q = u.RawQuery + "&" + q
	}
	v := *u
	v.RawQuery = q
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.String(), nil)
	if err != nil {
		return announceResult{}, err
	}
	req.Header.Set("User-Agent", userAgent)
	c := &http.Client{Transport: proxy.Through(px)}
	resp, err := c.Do(req)
	if err != nil {
		return announceResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return announceResult{}, i18n.Errorf("tracker answered HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return announceResult{}, err
	}
	v2, err := torrent.Decode(body)
	d, ok := v2.(map[string]any)
	if err != nil || !ok {
		return announceResult{}, i18n.New("invalid tracker answer")
	}
	if f, ok := d["failure reason"].([]byte); ok {
		return announceResult{}, i18n.Errorf("tracker: %s", strings.TrimSpace(string(f)))
	}
	var res announceResult
	count := func(key string) int { // no more than the answer of a UDP tracker can hold
		n, _ := d[key].(int64)
		return int(min(max(n, 0), math.MaxUint32))
	}
	res.interval = time.Duration(count("interval")) * time.Second
	res.seeders, res.leechers = count("complete"), count("incomplete")
	switch p := d["peers"].(type) {
	case []byte:
		res.peers = compactPeers(p, 4)
	case []any:
		for _, e := range p {
			pm, _ := e.(map[string]any)
			ip, _ := pm["ip"].([]byte)
			port, _ := pm["port"].(int64)
			if host := string(ip); (net.ParseIP(host) != nil || validHost(host)) && port > 0 && port < 65536 {
				res.peers = append(res.peers, net.JoinHostPort(string(ip), strconv.Itoa(int(port))))
			}
		}
	}
	if p, ok := d["peers6"].([]byte); ok {
		res.peers = append(res.peers, compactPeers(p, 16)...)
	}
	return res, nil
}

// validHost accepts the DNS names a tracker may give instead of an address.
func validHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	for _, c := range h {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

// compactPeers reads the addresses of a compact answer (BEP 23, BEP 7).
func compactPeers(b []byte, ipLen int) []string {
	var out []string
	for i := 0; i+ipLen+2 <= len(b); i += ipLen + 2 {
		ip := net.IP(b[i : i+ipLen])
		port := int(binary.BigEndian.Uint16(b[i+ipLen:]))
		if port > 0 && !ip.IsUnspecified() {
			out = append(out, net.JoinHostPort(ip.String(), strconv.Itoa(port)))
		}
	}
	return out
}

// announceUDP asks a UDP tracker (BEP 15).
func announceUDP(ctx context.Context, host string, r announceRequest) (announceResult, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "udp", host)
	if err != nil {
		return announceResult{}, err
	}
	defer conn.Close()
	ipLen := 4
	if ua, ok := conn.RemoteAddr().(*net.UDPAddr); ok && ua.IP.To4() == nil {
		ipLen = 16
	}
	exchange := func(req []byte, minLen int) ([]byte, error) {
		buf := make([]byte, 4096)
		for attempt, wait := 0, 4*time.Second; attempt < 3; attempt, wait = attempt+1, wait*2 {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if _, err := conn.Write(req); err != nil {
				return nil, err
			}
			_ = conn.SetReadDeadline(time.Now().Add(wait))
			n, err := conn.Read(buf)
			if err != nil {
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() {
					continue
				}
				return nil, err
			}
			if n < 8 || binary.BigEndian.Uint32(buf[4:]) != binary.BigEndian.Uint32(req[12:]) {
				continue
			}
			if binary.BigEndian.Uint32(buf) == 3 {
				return nil, i18n.Errorf("tracker: %s", strings.TrimSpace(string(buf[8:n])))
			}
			if n < minLen {
				return nil, i18n.New("invalid tracker answer")
			}
			return buf[:n], nil
		}
		return nil, i18n.New("tracker does not answer")
	}
	tx := make([]byte, 4)
	_, _ = rand.Read(tx)
	connect := make([]byte, 16)
	binary.BigEndian.PutUint64(connect, 0x41727101980)
	copy(connect[12:], tx)
	resp, err := exchange(connect, 16)
	if err != nil {
		return announceResult{}, err
	}
	connID := binary.BigEndian.Uint64(resp[8:])
	events := map[string]uint32{"": 0, "completed": 1, "started": 2, "stopped": 3}
	req := make([]byte, 98)
	binary.BigEndian.PutUint64(req, connID)
	binary.BigEndian.PutUint32(req[8:], 1)
	_, _ = rand.Read(req[12:16])
	copy(req[16:], r.hash[:])
	copy(req[36:], r.peerID[:])
	binary.BigEndian.PutUint64(req[56:], uint64(r.downloaded))
	binary.BigEndian.PutUint64(req[64:], uint64(r.left))
	binary.BigEndian.PutUint64(req[72:], uint64(r.uploaded))
	binary.BigEndian.PutUint32(req[80:], events[r.event])
	_, _ = rand.Read(req[88:92]) // key
	binary.BigEndian.PutUint32(req[92:], uint32(r.numWant))
	binary.BigEndian.PutUint16(req[96:], uint16(r.port))
	resp, err = exchange(req, 20)
	if err != nil {
		return announceResult{}, err
	}
	return announceResult{
		interval: time.Duration(binary.BigEndian.Uint32(resp[8:])) * time.Second,
		leechers: int(binary.BigEndian.Uint32(resp[12:])),
		seeders:  int(binary.BigEndian.Uint32(resp[16:])),
		peers:    compactPeers(resp[20:], ipLen),
	}, nil
}

type trackerResult struct {
	url string
	res announceResult
	err error
}

type trackerInfo struct {
	answered          bool
	seeders, leechers int
	err               string
}

// The reasons why a torrent without a tracker cannot find its peers.
var (
	errNoTracker        error = userError("no tracker: this torrent needs the DHT, which is turned off in Settings › Torrent client")
	errNoTrackerProxy   error = userError("no tracker: this torrent needs the DHT, which is stopped while the downloads go through the proxy (VPN)")
	errNoTrackerPrivate error = userError("no tracker: this torrent comes from a private site, for which the DHT is never used")
)

// noSource is why a running torrent without a tracker finds nobody, "" when
// the DHT looks for its peers.
func (r *runner) noSource() string {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	switch state := r.s.dhtStateLocked(); {
	case !r.t.open():
		return errNoTrackerPrivate.Error()
	case state == DHTProxy:
		return errNoTrackerProxy.Error()
	case state == DHTOff:
		return errNoTracker.Error()
	}
	return ""
}

func mergeTrackers(a, b []string) []string {
	out := append([]string(nil), a...)
	for _, u := range b {
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out
}

func (r *runner) trackerLoop(url string, kick chan string) {
	event, wait, fails, ok := "started", time.Duration(0), 0, false
	moved := r.s.portChange()
	for {
		select {
		case <-r.ctx.Done():
			if ok {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_, _ = announce(ctx, r.proxy(), url, r.announceRequest("stopped"))
				cancel()
			}
			return
		case e := <-kick:
			event = e
		case <-moved:
		case <-time.After(wait):
		}
		moved = r.s.portChange()
		res, err := announce(r.ctx, r.proxy(), url, r.announceRequest(event))
		if r.ctx.Err() != nil {
			continue
		}
		select {
		case r.tracked <- trackerResult{url: url, res: res, err: err}:
		case <-r.ctx.Done():
			continue
		}
		if err != nil {
			fails++
			wait = min(time.Duration(1<<min(fails, 5))*time.Minute, 30*time.Minute)
			if errors.Is(err, errUDPProxy) {
				wait = 24 * time.Hour
			}
			continue
		}
		ok, fails, event = true, 0, ""
		wait = min(max(res.interval, 2*time.Minute), 30*time.Minute)
	}
}

func (r *runner) proxy() proxy.Settings {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return r.s.cfg.Proxy
}

func (r *runner) announceRequest(event string) announceRequest {
	left := r.left.Load()
	if r.meta == nil {
		left = 1 << 30
	}
	return announceRequest{hash: r.t.hash, peerID: r.s.peerID, port: r.s.announced(), uploaded: r.sentTotal.Load(),
		downloaded: r.total.Load(), left: left, event: event, numWant: 80}
}

func (r *runner) trackerDone(tr trackerResult) {
	info := r.trackers[tr.url]
	if info == nil {
		return
	}
	if tr.err != nil {
		// an HTTP error holds the address of the tracker, with its passkey
		info.err = diag.RedactLinks(tr.err.Error())
		return
	}
	info.answered, info.err, info.seeders, info.leechers = true, "", tr.res.seeders, tr.res.leechers
	for _, a := range tr.res.peers {
		r.addPeer(a, fromTracker)
	}
	r.connect()
}
