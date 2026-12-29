package bt

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"cinearr/internal/bt/mse"
	"cinearr/internal/bt/portmap"
	"cinearr/internal/i18n"
	"cinearr/internal/proxy"
	"cinearr/internal/safefile"
	"cinearr/internal/torrent"
)

const userAgent = "Cinearr"

// States of a torrent.
const (
	StateQueued      = "queued"      // waits for its turn to download
	StatePaused      = "paused"      // paused by the user
	StateMetadata    = "metadata"    // magnet link: fetching the file list
	StateChecking    = "checking"    // checking the files already there
	StateDownloading = "downloading" // receiving data
	StateStalled     = "stalled"     // active, but nothing received for a minute
	StateSeeding     = "seeding"     // complete, sharing
	StateCompleted   = "completed"   // complete, seeding over
	StateError       = "error"
)

// Config is the configuration of the client (Settings › Torrent client).
type Config struct {
	Port int
	// Proxy carries the trackers and the peers (the SOCKS5 proxy of a VPN);
	// with a proxy, no connection is accepted from the outside and the UDP
	// trackers are not asked.
	Proxy proxy.Settings
	// DHT finds the peers of the public torrents without a tracker; it uses
	// the UDP port of the same number, and stops with a proxy.
	DHT bool
	// UTP also calls and accepts the peers over this UDP port (µTP); it
	// stops with a proxy.
	UTP bool
	// PortMap asks the router to open the port; it stops with a proxy.
	PortMap bool
	// Encryption of the connections with the peers.
	Encryption mse.Policy
	DownLimit  int64 // bytes per second, 0: no limit
	UpLimit    int64
	MaxPeers   int     // per torrent
	RatioLimit float64 // < 0: no limit
	SeedTime   time.Duration
}

// Stats is the live state of an active torrent.
type Stats struct {
	State                  string
	Peers, Seeds           int
	SwarmSeeds, SwarmPeers int
	DownRate, UpRate       int64
	ETA                    int64
	HavePieces             int
	StalledFor             time.Duration
	TrackerError           string
	Trackers               []TrackerStatus
	DHTAsked               bool // the DHT was searched
	DHTPeers               int  // peers it gave
}

// TrackerStatus is a tracker of a torrent. Its URL often holds the passkey
// of the user: it is never shown whole.
type TrackerStatus struct {
	URL          string
	Answered     bool // at least once since the torrent runs
	Seeds, Peers int  // announced
	Error        string
}

// Torrent is a torrent of the session (its fields are guarded by the
// session lock).
type Torrent struct {
	hash        [20]byte
	name        string
	savePath    string
	placed      bool // savePath is decided (place)
	magnet      string
	trackers    []string
	meta        *Meta
	have        bitfield
	checkedAt   time.Time
	added       time.Time
	completedAt time.Time
	paused      bool
	done        bool
	seedingDone bool
	sequential  bool
	manualSeed  bool // seeding resumed by the user: the limits no longer apply
	seedOnly    bool // shares data already there, never asks a piece (cross-seed)
	private     bool // comes from a private site
	public      bool // comes from a public site (magnet link): see open
	labels      []string
	order       int64
	uploaded    int64
	downloaded  int64
	seedSeconds int64
	err         string
	stats       Stats
	run         *runner
}

// Status describes a torrent for Cinearr and its interface.
type Status struct {
	Hash         string    `json:"hash"`
	Name         string    `json:"name"`
	Size         int64     `json:"size"`
	Progress     float64   `json:"progress"`
	State        string    `json:"state"`
	Error        string    `json:"error,omitempty"`
	TrackerError string    `json:"trackerError,omitempty"`
	DownRate     int64     `json:"downRate"`
	UpRate       int64     `json:"upRate"`
	ETA          int64     `json:"eta"`
	Peers        int       `json:"peers"`
	Seeds        int       `json:"seeds"`
	SwarmSeeds   int       `json:"swarmSeeds"`
	SwarmPeers   int       `json:"swarmPeers"`
	Downloaded   int64     `json:"downloaded"`
	Uploaded     int64     `json:"uploaded"`
	Ratio        float64   `json:"ratio"`
	Queue        int       `json:"queue,omitempty"` // place in the queue, 1 = next
	Added        time.Time `json:"added"`
	Completed    time.Time `json:"completed,omitzero"`
	SavePath     string    `json:"savePath"`
	ContentPath  string    `json:"contentPath"`
	Done         bool      `json:"done"`
	SeedingDone  bool      `json:"seedingDone"`
	Paused       bool      `json:"paused"`
	Private      bool      `json:"private"`
	Sequential   bool      `json:"sequential"`
	SeedOnly     bool      `json:"seedOnly,omitempty"`
	Labels       []string  `json:"labels,omitempty"`
}

// AddOptions are the options of a new torrent.
type AddOptions struct {
	SavePath   string
	Sequential bool
	Paused     bool
	Labels     []string // shown with the torrent (the indexer it comes from)
	// SeedOnly shares data already in SavePath and never asks a piece to
	// the peers (the cross-seed): the torrent is added only when all its
	// pieces are there (ErrIncomplete otherwise), and stops for good when
	// its files change.
	SeedOnly bool
	// Private tells that the torrent comes from a private site: it is only
	// told to its trackers, even before its metadata are known.
	Private bool
}

// ErrIncomplete is returned by AddTorrent with SeedOnly when the data in
// the download folder are not those of the torrent.
var ErrIncomplete error = userError("the files in the folder are not those of this torrent")

// Session is the integrated client: its torrents, the queue (one download
// at a time, the finished torrents seeding beside it) and the connections
// from other peers.
type Session struct {
	// Protected reports a file that no torrent saved in dir may write in (the
	// library). Set before Start.
	Protected func(path, dir string) bool

	dir    string // data folder of the client: state.json and the .torrent files
	logf   func(format string, args ...any)
	peerID [20]byte

	saving    sync.Mutex // one writing of state at a time, in order
	state     *safefile.File
	recovered *safefile.Recovery // state could not be read

	mu        sync.Mutex
	cfg       Config
	port      int
	torrents  map[[20]byte]*Torrent
	nextOrder int64
	ln        net.Listener
	udp       *udpPort // nil: closed
	router    *portmap.Mapper
	told      int           // port given to the others
	moved     chan struct{} // closed when it changes
	started   bool
	closed    bool
	dirty     bool
	savedAt   time.Time
	oddAt     time.Time // of the first line of oddity in this minute
	odd       int

	down, up limiter
	wake     chan struct{}
	quit     chan struct{}
	loopDone chan struct{}
}

// NewSession prepares the client; Start loads its torrents and starts it.
func NewSession(dir string, logf func(format string, args ...any)) *Session {
	s := &Session{dir: dir, state: safefile.New(filepath.Join(dir, "state.json")), logf: logf, torrents: map[[20]byte]*Torrent{}, wake: make(chan struct{}, 1),
		moved: make(chan struct{}), quit: make(chan struct{}), loopDone: make(chan struct{})}
	s.router = portmap.New(filepath.Join(dir, "router.json"), logf, s.portMoved)
	copy(s.peerID[:], "-CI0700-")
	const chars = "0123456789abcdefghijklmnopqrstuvwxyz"
	r := make([]byte, 12)
	_, _ = rand.Read(r)
	for i, b := range r {
		s.peerID[8+i] = chars[int(b)%len(chars)]
	}
	return s
}

// Configure applies the settings (the listening port and the proxy change
// the connections from the outside).
func (s *Session) Configure(c Config) {
	s.down.set(c.DownLimit)
	s.up.set(c.UpLimit)
	s.mu.Lock()
	proxied := c.Proxy != s.cfg.Proxy
	running := s.started && !s.closed
	restart := running && (c.Port != s.cfg.Port || proxied || c.DHT != s.cfg.DHT || c.UTP != s.cfg.UTP)
	s.cfg = c
	s.mu.Unlock()
	if restart {
		s.listen()
	} else if running {
		s.askRouter()
	}
	if restart && proxied {
		// the connections made the other way end: the torrents start again
		s.mu.Lock()
		for _, t := range s.torrents {
			if t.run != nil {
				t.run.cancel()
			}
		}
		s.mu.Unlock()
	}
	s.wakeUp()
}

// Start loads the torrents and starts the client (once).
func (s *Session) Start() error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return nil
	}
	s.started = true
	s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	s.load()
	s.listen()
	go s.loop()
	return nil
}

// Started reports whether the client runs.
func (s *Session) Started() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.started && !s.closed
}

// Close stops the torrents (the trackers are told) and saves their state.
func (s *Session) Close() {
	s.mu.Lock()
	if !s.started || s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	var runs []*runner
	for _, t := range s.torrents {
		if t.run != nil {
			runs = append(runs, t.run)
			t.run.cancel()
		}
	}
	ln, udp := s.ln, s.udp
	s.ln, s.udp = nil, nil
	s.mu.Unlock()
	router := make(chan struct{})
	go func() { s.router.Close(); close(router) }()
	close(s.quit)
	<-s.loopDone
	if ln != nil {
		ln.Close()
	}
	deadline := time.After(5 * time.Second)
	for _, r := range runs {
		select {
		case <-r.done:
		case <-deadline:
		}
	}
	s.closeUDP(udp)
	s.write(s.state.WriteBoth) // the last word: the previous version is of no use
	<-router
}

func (s *Session) wakeUp() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// loop schedules the torrents and saves their state.
func (s *Session) loop() {
	defer close(s.loopDone)
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	nodesSaved := time.Now()
	for {
		s.schedule()
		s.mu.Lock()
		save, udp := s.dirty && time.Since(s.savedAt) > 30*time.Second, s.udp
		s.mu.Unlock()
		if udp != nil && time.Since(nodesSaved) > 10*time.Minute {
			nodesSaved = time.Now()
			s.saveDHT(udp)
		}
		if save {
			s.save()
		}
		select {
		case <-s.quit:
			return
		case <-s.wake:
		case <-t.C:
		}
	}
}

// stallTurn is how long a download that receives nothing keeps its turn
// while others wait.
const stallTurn = 10 * time.Minute

// schedule runs one download at a time, the first of the queue, and lets
// the finished torrents seed.
func (s *Session) schedule() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	var waiting []*Torrent
	var current *Torrent
	seeding := 0
	for _, t := range s.torrents {
		if t.run != nil && !t.done {
			current = t
		}
		if t.run != nil && t.done {
			seeding++
		}
		if !t.done && !t.paused && t.err == "" && !t.seedOnly {
			waiting = append(waiting, t)
		}
	}
	sort.Slice(waiting, func(i, j int) bool { return waiting[i].order < waiting[j].order })
	var want *Torrent
	if len(waiting) > 0 {
		want = waiting[0]
		if want == current && len(waiting) > 1 && current.stats.StalledFor > stallTurn {
			// a download that receives nothing gives its turn to the next one
			s.nextOrder++
			current.order = s.nextOrder
			current.stats.StalledFor = 0
			s.dirty = true
			want = waiting[1]
			s.logf("[bt] %s: nothing received for %s, its turn goes to %s", current.name, stallTurn, want.name)
		}
	}
	if current != nil && current != want {
		current.run.cancel() // back in the queue; the next one starts once it has stopped
		return
	}
	if current == nil && want != nil && want.run == nil {
		s.start(want)
	}
	for _, t := range s.torrents {
		if t.done && t.run == nil && !t.paused && !t.seedingDone && t.err == "" && seeding < 20 {
			s.start(t)
			seeding++
		}
	}
}

func (s *Session) start(t *Torrent) {
	r := newRunner(s, t)
	t.run = r
	t.stats = Stats{}
	go r.run()
}

// runnerDone is called by a loop that ends.
func (s *Session) runnerDone(r *runner) {
	s.mu.Lock()
	if r.t.run == r {
		r.t.run = nil
		r.t.stats = Stats{}
	}
	s.dirty = true
	s.mu.Unlock()
	s.wakeUp()
}

// ---------------------------------------------------------------------------
// Connections from other peers

func (s *Session) listen() {
	defer s.askRouter()
	s.mu.Lock()
	if s.ln != nil {
		s.ln.Close()
		s.ln = nil
	}
	udp := s.udp
	s.udp = nil
	cfg := s.cfg
	s.port, s.told = cfg.Port, cfg.Port
	s.mu.Unlock()
	s.closeUDP(udp)
	if udp = s.openUDP(cfg); udp != nil {
		s.mu.Lock()
		if s.closed || s.udp != nil {
			s.mu.Unlock()
			s.closeUDP(udp)
			return
		}
		s.udp = udp
		s.mu.Unlock()
	}
	if cfg.Proxy.URL() != nil || cfg.Port <= 0 {
		return // through a proxy, the real address is never given to the peers
	}
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(cfg.Port))
	if err != nil {
		s.logf("[bt] port %d not available: %v", cfg.Port, err)
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		ln.Close()
		return
	}
	s.ln = ln
	s.mu.Unlock()
	go s.take(ln.Accept)
}

// take receives the connections of the other clients, until the end of
// accept.
func (s *Session) take(accept func() (net.Conn, error)) {
	pending := make(chan struct{}, 64) // handshakes in progress
	for {
		c, err := accept()
		if err != nil {
			return
		}
		select {
		case pending <- struct{}{}:
			go func() {
				defer func() { <-pending }()
				s.incoming(c)
			}()
		default:
			c.Close()
		}
	}
}

func (s *Session) incoming(c net.Conn) {
	var target *runner
	raw := c
	defer func() {
		if e := recover(); e != nil {
			s.oddity("connection refused, %v", recovered(e))
			raw.Close()
		}
	}()
	c, err := s.recognise(raw)
	if err != nil {
		raw.Close()
		return
	}
	hi, err := handshake(c, nil, s.peerID, false, func(h [20]byte) (known, dht bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if t := s.torrents[h]; t != nil && t.run != nil {
			target = t.run
			return true, s.udp != nil && s.udp.dht != nil && t.open()
		}
		return false, false
	})
	if err != nil {
		c.Close()
		return
	}
	select {
	case target.events <- event{conn: c, addr: c.RemoteAddr().String(), hello: hi, incoming: true, utp: isUTP(raw)}:
	case <-target.ctx.Done():
		c.Close()
	case <-time.After(5 * time.Second):
		c.Close()
	}
}

// recognise ends the encryption exchange of a connection received, when
// there is one.
func (s *Session) recognise(c net.Conn) (net.Conn, error) {
	s.mu.Lock()
	policy := s.cfg.Encryption
	s.mu.Unlock()
	return mse.Server(c, policy, func() [][20]byte {
		s.mu.Lock()
		defer s.mu.Unlock()
		var keys [][20]byte
		for h, t := range s.torrents {
			if t.run != nil {
				keys = append(keys, h)
			}
		}
		return keys
	})
}

// Port is the port the client listens on (0: none).
func (s *Session) Port() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln == nil {
		return 0
	}
	return s.ln.Addr().(*net.TCPAddr).Port
}

// askRouter tells which ports the router has to open: those that listen,
// unless the option is off or the downloads go through the proxy.
func (s *Session) askRouter() {
	s.mu.Lock()
	var p portmap.Ports
	if s.cfg.PortMap && s.cfg.Proxy.URL() == nil && s.ln != nil {
		p.TCP = s.ln.Addr().(*net.TCPAddr).Port
		if s.udp != nil {
			p.UDP = s.udp.port()
		}
	}
	s.mu.Unlock()
	s.router.Set(p)
}

// LeaveRouter withdraws the port open on the router and asks nothing more,
// until the next Configure: another client is used.
func (s *Session) LeaveRouter() {
	s.mu.Lock()
	s.cfg.PortMap = false
	s.mu.Unlock()
	s.router.Set(portmap.Ports{})
}

// OpenPort is the port that the router opened on the Internet (0: none).
func (s *Session) OpenPort() int { return s.router.Open() }

// announced is the port the others are told: ours, or the one the router
// opened instead when it was taken.
func (s *Session) announced() int {
	if n := s.router.Outside(); n != 0 {
		return n
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.port
}

// portMoved is called when the router opens or closes a port: the others
// are told again when the number changes.
func (s *Session) portMoved() {
	n := s.announced()
	s.mu.Lock()
	defer s.mu.Unlock()
	if n != s.told {
		s.told = n
		close(s.moved)
		s.moved = make(chan struct{})
	}
}

// portChange is closed when the port to tell changes.
func (s *Session) portChange() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.moved
}

// ---------------------------------------------------------------------------
// Torrents

// ErrUnknown is returned for a torrent the client does not have.
var ErrUnknown = errors.New("unknown torrent")

func parseHash(h string) ([20]byte, error) {
	var out [20]byte
	b, err := hex.DecodeString(strings.TrimSpace(h))
	if err != nil || len(b) != 20 {
		return out, ErrUnknown
	}
	copy(out[:], b)
	return out, nil
}

// AddTorrent adds a .torrent file; a torrent already there is kept.
func (s *Session) AddTorrent(data []byte, o AddOptions) (string, error) {
	m, err := ParseTorrent(data)
	if err != nil {
		return "", err
	}
	if o.SeedOnly {
		if strings.TrimSpace(o.SavePath) == "" {
			return "", i18n.New("no download folder")
		}
		// every piece checked before anything is added: nothing is written
		if !complete(filepath.Clean(o.SavePath), m, func() bool { return false }) {
			return "", ErrIncomplete
		}
	}
	return s.add(m, "", m.Trackers, o)
}

// complete reports that all the pieces of m are in dir, reading the files
// without ever creating or changing one, until stop.
func complete(dir string, m *Meta, stop func() bool) bool {
	st := newStorage(dir, m)
	defer st.Close()
	buf := make([]byte, m.PieceLength)
	for i := 0; i < m.NumPieces(); i++ {
		if stop() || !st.verify(i, buf) {
			return false
		}
	}
	return true
}

// AddMagnet adds a magnet link: its file list is asked to the peers that
// its trackers and the DHT give.
func (s *Session) AddMagnet(link string, o AddOptions) (string, error) {
	mg, err := torrent.ParseMagnet(link)
	if err != nil {
		return "", err
	}
	return s.addHash(mg.InfoHash, link, mg.Name, mg.Trackers, o)
}

func (s *Session) addHash(hexHash, link, name string, trackers []string, o AddOptions) (string, error) {
	h, err := parseHash(hexHash)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	_, known := s.torrents[h]
	s.mu.Unlock()
	if known {
		return strings.ToUpper(hexHash), nil
	}
	if b, err := os.ReadFile(filepath.Join(s.dir, strings.ToUpper(hexHash)+".torrent")); err == nil {
		if m, err := ParseTorrent(b); err == nil && m.Hash == h {
			return s.add(m, link, mergeTrackers(m.Trackers, trackers), o)
		}
	}
	if len(trackers) == 0 {
		// only the DHT can find its peers
		s.mu.Lock()
		state := s.dhtStateLocked()
		s.mu.Unlock()
		switch {
		case o.Private:
			return "", errNoTrackerPrivate
		case state == DHTProxy:
			return "", errNoTrackerProxy
		case state == DHTOff:
			return "", errNoTracker
		}
	}
	return s.addTorrent(&Torrent{hash: h, name: cleanSegment(name), magnet: link, trackers: trackers, public: !o.Private}, o)
}

func (s *Session) add(m *Meta, link string, trackers []string, o AddOptions) (string, error) {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return "", err
	}
	if err := safefile.Write(filepath.Join(s.dir, m.HexHash()+".torrent"), m.TorrentFile()); err != nil {
		return "", err
	}
	return s.addTorrent(&Torrent{hash: m.Hash, name: m.Name, magnet: link, trackers: trackers, meta: m}, o)
}

func (s *Session) addTorrent(t *Torrent, o AddOptions) (string, error) {
	if strings.TrimSpace(o.SavePath) == "" {
		return "", i18n.New("no download folder")
	}
	hash := strings.ToUpper(hex.EncodeToString(t.hash[:]))
	s.mu.Lock()
	if old := s.torrents[t.hash]; old != nil {
		if old.meta == nil && t.meta != nil {
			old.meta, old.name = t.meta, t.meta.Name
		}
		s.mu.Unlock()
		return hash, nil
	}
	s.nextOrder++
	t.order, t.added = s.nextOrder, time.Now()
	t.savePath, t.sequential, t.paused, t.labels, t.private = filepath.Clean(o.SavePath), o.Sequential, o.Paused, o.Labels, o.Private
	if o.SeedOnly && t.meta != nil { // checked by AddTorrent: complete, seeding
		t.seedOnly, t.done, t.sequential = true, true, false
		t.have = fullBitfield(t.meta.NumPieces())
		t.checkedAt, t.completedAt = time.Now(), time.Now()
	}
	s.torrents[t.hash] = t
	s.dirty = true
	s.mu.Unlock()
	s.logf("[bt] %s added", t.name)
	s.save()
	s.wakeUp()
	return hash, nil
}

func (s *Session) find(hash string) (*Torrent, error) {
	h, err := parseHash(hash)
	if err != nil {
		return nil, err
	}
	if t := s.torrents[h]; t != nil {
		return t, nil
	}
	return nil, ErrUnknown
}

// Pause stops a torrent until it is resumed; a download gives its turn
// to the next one.
func (s *Session) Pause(hash string) error {
	s.mu.Lock()
	t, err := s.find(hash)
	if err == nil {
		t.paused = true
		s.dirty = true
		if t.run != nil {
			t.run.cancel()
		}
	}
	s.mu.Unlock()
	s.wakeUp()
	return err
}

// Resume takes back a paused torrent: in the queue for a download, seeding
// again (without the limits) for a finished one. It also clears an error.
func (s *Session) Resume(hash string) error {
	s.mu.Lock()
	t, err := s.find(hash)
	if err == nil {
		t.paused = false
		if !t.seedOnly || t.done { // a seed-only torrent whose data changed stays stopped
			t.err = ""
		}
		if t.done && t.seedingDone {
			t.seedingDone, t.manualSeed = false, true
		}
		s.dirty = true
	}
	s.mu.Unlock()
	s.wakeUp()
	return err
}

// StopSeeding stops a finished torrent for good (its seeding is over).
func (s *Session) StopSeeding(hash string) error {
	s.mu.Lock()
	t, err := s.find(hash)
	if err == nil && t.done {
		t.seedingDone, t.manualSeed = true, false
		s.dirty = true
		if t.run != nil {
			t.run.cancel()
		}
	}
	s.mu.Unlock()
	s.wakeUp()
	return err
}

// MoveToTop makes a waiting torrent the next download: the one running
// goes back to the queue, right after it.
func (s *Session) MoveToTop(hash string) error {
	s.mu.Lock()
	t, err := s.find(hash)
	if err == nil && !t.done {
		low := t.order
		for _, o := range s.torrents {
			low = min(low, o.order)
		}
		t.order, t.paused = low-1, false
		s.dirty = true
	}
	s.mu.Unlock()
	s.wakeUp()
	return err
}

// Remove deletes a torrent; with deleteData, its files too: only those of
// the torrent, in its download folder, and never one of another download nor
// one that keep (given the file and the download folder) protects.
func (s *Session) Remove(hash string, deleteData bool, keep func(path, dir string) bool) error {
	s.mu.Lock()
	t, err := s.find(hash)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	delete(s.torrents, t.hash)
	s.dirty = true
	r := t.run
	if r != nil {
		r.cancel()
	}
	s.mu.Unlock()
	if r != nil {
		select {
		case <-r.done:
		case <-time.After(10 * time.Second):
		}
	}
	_ = os.Remove(filepath.Join(s.dir, strings.ToUpper(hex.EncodeToString(t.hash[:]))+".torrent"))
	s.save()
	s.wakeUp()
	if deleteData && t.meta != nil {
		others := s.filesOfOthers(t)
		err = newStorage(t.savePath, t.meta).remove(func(p string) bool {
			return others[pathKey(p)] || keep != nil && keep(p, t.savePath)
		})
	}
	if t.inOwnFolder() {
		_ = os.Remove(t.savePath) // only when empty
	}
	return err
}

// Files lists the files of a torrent (none before the metadata of a
// magnet link), with their paths relative to the download folder.
func (s *Session) Files(hash string) ([]FileEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.find(hash)
	if err != nil || t.meta == nil {
		return nil, err
	}
	var out []FileEntry
	for _, f := range t.meta.Files {
		if !f.Pad {
			out = append(out, f)
		}
	}
	return out, nil
}

// Trackers lists the trackers of a torrent, with what they answered while
// it runs.
func (s *Session) Trackers(hash string) ([]TrackerStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.find(hash)
	if err != nil {
		return nil, err
	}
	if t.run != nil && len(t.stats.Trackers) > 0 {
		return slices.Clone(t.stats.Trackers), nil
	}
	urls := t.trackers
	if t.meta != nil {
		urls = mergeTrackers(t.meta.Trackers, urls)
	}
	out := make([]TrackerStatus, len(urls))
	for i, u := range urls {
		out[i].URL = u
	}
	return out, nil
}

// List returns the torrents: the download, the queue in its order, then
// the finished ones, the most recent first.
func (s *Session) List() []Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	queue := s.queueLocked()
	out := make([]Status, 0, len(s.torrents))
	for _, t := range s.torrents {
		out = append(out, s.statusLocked(t, queue))
	}
	rank := func(st Status) int {
		switch {
		case !st.Done && st.Queue == 0 && !st.Paused && st.State != StateError:
			return 0
		case !st.Done:
			return 1
		}
		return 2
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if rank(a) != rank(b) {
			return rank(a) < rank(b)
		}
		if a.Queue != b.Queue {
			return a.Queue < b.Queue
		}
		return a.Added.After(b.Added)
	})
	return out
}

// Get returns the state of a torrent.
func (s *Session) Get(hash string) (Status, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.find(hash)
	if err != nil {
		return Status{}, false
	}
	return s.statusLocked(t, s.queueLocked()), true
}

// queueLocked numbers the torrents waiting for their turn.
func (s *Session) queueLocked() map[*Torrent]int {
	var waiting []*Torrent
	for _, t := range s.torrents {
		if !t.done && !t.paused && t.err == "" && t.run == nil && !t.seedOnly {
			waiting = append(waiting, t)
		}
	}
	sort.Slice(waiting, func(i, j int) bool { return waiting[i].order < waiting[j].order })
	out := map[*Torrent]int{}
	for i, t := range waiting {
		out[t] = i + 1
	}
	return out
}

func (s *Session) statusLocked(t *Torrent, queue map[*Torrent]int) Status {
	st := Status{Hash: strings.ToUpper(hex.EncodeToString(t.hash[:])), Name: t.name, State: t.stats.State, Error: t.err,
		TrackerError: t.stats.TrackerError, DownRate: t.stats.DownRate, UpRate: t.stats.UpRate, ETA: -1,
		Peers: t.stats.Peers, Seeds: t.stats.Seeds, SwarmSeeds: t.stats.SwarmSeeds, SwarmPeers: t.stats.SwarmPeers,
		Downloaded: t.downloaded, Uploaded: t.uploaded, Queue: queue[t], Added: t.added, Completed: t.completedAt,
		SavePath: t.savePath, Done: t.done, SeedingDone: t.seedingDone, Paused: t.paused, Sequential: t.sequential, SeedOnly: t.seedOnly, Labels: t.labels,
		ContentPath: filepath.Join(t.savePath, filepath.FromSlash(t.name))}
	if t.meta != nil {
		st.Size, st.Private = t.meta.Length, t.meta.Private
		n := t.meta.NumPieces()
		have := t.stats.HavePieces
		if t.run == nil || t.stats.State == "" || t.stats.State == StateChecking {
			have = t.have.count(n)
		}
		st.Progress = float64(have) / float64(n)
		if t.done {
			st.Progress = 1
		}
		if t.meta.Length > 0 {
			st.Ratio = float64(t.uploaded) / float64(t.meta.Length)
		}
		if t.run != nil && t.stats.ETA >= 0 {
			st.ETA = t.stats.ETA
		}
	}
	if t.run == nil || st.State == "" {
		switch {
		case t.err != "":
			st.State = StateError
		case t.paused:
			st.State = StatePaused
		case t.done && t.seedingDone:
			st.State = StateCompleted
		case t.done:
			st.State = StateSeeding
		default:
			st.State = StateQueued
		}
	}
	return st
}

// ---------------------------------------------------------------------------
// State on disk

type savedTorrent struct {
	Hash        string    `json:"hash"`
	Name        string    `json:"name"`
	SavePath    string    `json:"savePath"`
	Placed      bool      `json:"placed,omitempty"`
	Magnet      string    `json:"magnet,omitempty"`
	Trackers    []string  `json:"trackers,omitempty"`
	Have        []byte    `json:"have,omitempty"`
	CheckedAt   time.Time `json:"checkedAt,omitzero"`
	Added       time.Time `json:"added"`
	Completed   time.Time `json:"completed,omitzero"`
	Paused      bool      `json:"paused,omitempty"`
	Done        bool      `json:"done,omitempty"`
	SeedingDone bool      `json:"seedingDone,omitempty"`
	ManualSeed  bool      `json:"manualSeed,omitempty"`
	Sequential  bool      `json:"sequential,omitempty"`
	SeedOnly    bool      `json:"seedOnly,omitempty"`
	Order       int64     `json:"order"`
	Uploaded    int64     `json:"uploaded"`
	Downloaded  int64     `json:"downloaded"`
	SeedSeconds int64     `json:"seedSeconds"`
	Error       string    `json:"error,omitempty"`
	Labels      []string  `json:"labels,omitempty"`
	Private     bool      `json:"private,omitempty"`
	Public      bool      `json:"public,omitempty"`
}

func (s *Session) save() { s.write(s.state.Write) }

func (s *Session) write(write func([]byte) error) {
	s.saving.Lock()
	defer s.saving.Unlock()
	s.mu.Lock()
	list := make([]savedTorrent, 0, len(s.torrents))
	for _, t := range s.torrents {
		list = append(list, savedTorrent{Hash: strings.ToUpper(hex.EncodeToString(t.hash[:])), Name: t.name, SavePath: t.savePath, Placed: t.placed,
			Magnet: t.magnet, Trackers: t.trackers, Have: append([]byte(nil), t.have...), CheckedAt: t.checkedAt, Added: t.added,
			Completed: t.completedAt, Paused: t.paused, Done: t.done, SeedingDone: t.seedingDone, ManualSeed: t.manualSeed,
			Sequential: t.sequential, SeedOnly: t.seedOnly, Order: t.order, Uploaded: t.uploaded, Downloaded: t.downloaded, SeedSeconds: t.seedSeconds, Error: t.err, Labels: t.labels,
			Private: t.private, Public: t.public})
	}
	s.dirty = false
	s.savedAt = time.Now()
	s.mu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i].Order < list[j].Order })
	if len(list) == 0 && s.state.Damaged() {
		return // a list that could not be read is not replaced by an empty one
	}
	data, err := json.MarshalIndent(list, "", " ")
	if err == nil {
		err = write(data)
	}
	if err != nil {
		s.logf("[bt] state not saved: %v", err)
	}
}

// Recovered tells that the list of the torrents could not be read when the
// client started, and what it goes on with (nil: it was).
func (s *Session) Recovered() *safefile.Recovery {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recovered
}

func (s *Session) load() {
	_ = os.Chmod(filepath.Join(s.dir, "state.json"), 0o600) // readable by others with an earlier version
	list, r, err := safefile.ReadList[savedTorrent](s.state)
	if r != nil {
		r.File = filepath.Base(s.dir) + "/" + r.File
		if err != nil && r.Kept > 0 {
			r.Aside = s.state.SetAside()
			defer s.save()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recovered = r
	for _, v := range list {
		h, err := parseHash(v.Hash)
		if err != nil {
			continue
		}
		t := &Torrent{hash: h, name: v.Name, savePath: v.SavePath, magnet: v.Magnet, trackers: v.Trackers, have: v.Have,
			placed:    v.Placed || v.Done || len(v.Have) > 0, // started by an older version: never moved
			checkedAt: v.CheckedAt, added: v.Added, completedAt: v.Completed, paused: v.Paused, done: v.Done,
			seedingDone: v.SeedingDone, manualSeed: v.ManualSeed, sequential: v.Sequential, seedOnly: v.SeedOnly, order: v.Order,
			uploaded: v.Uploaded, downloaded: v.Downloaded, seedSeconds: v.SeedSeconds, err: v.Error, labels: v.Labels,
			private: v.Private, public: v.Public}
		file := filepath.Join(s.dir, v.Hash+".torrent")
		_ = os.Chmod(file, 0o600) // it may hold a passkey
		if b, err := os.ReadFile(file); err == nil {
			if m, err := ParseTorrent(b); err == nil && m.Hash == h {
				t.meta = m
				if len(t.have) != (m.NumPieces()+7)/8 {
					t.have = nil
				}
			}
		}
		s.torrents[h] = t
		s.nextOrder = max(s.nextOrder, v.Order)
	}
}
